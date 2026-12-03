//Orquestrar a rede P2P da blockchain e expoe os endpoits para aclopamento

package blockchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
	"vumbora/internal/cripto"
)

// aqui é devolvida por um peer ao validar um bloco candidato
type RespostaEndosso struct {
	Ok         bool   `json:"ok"`
	Validador  string `json:"validador"`
	Assinatura string `json:"assinatura,omitempty"`
	Msg        string `json:"msg,omitempty"`
}

// padroniza respostas dos endpoints da blockchain
type RespostaStatusBloco struct {
	Ok  bool   `json:"ok"`
	Msg string `json:"msg"`
}

// coordena a comunicacao P2P de consenso PoA sobre uma Cadeia local
type NoBlockchain struct {
	empresaID   string
	cadeia      *Cadeia
	peers       map[string]string // map[EmpresaID]URL_HTTP
	httpClient  *http.Client
	propostaSem chan struct{} // semaforo CSP de capacidade 1 para serializar proposicoes locais
}

// instancia o coordenador P2P com DisableKeepAlives e timeout estrito
func NovoNoBlockchain(empresaID string, cadeia *Cadeia, peers map[string]string) *NoBlockchain {
	peersCopia := make(map[string]string, len(peers))
	for k, v := range peers {
		peersCopia[k] = v
	}
	return &NoBlockchain{
		empresaID: empresaID,
		cadeia:    cadeia,
		peers:     peersCopia,
		httpClient: &http.Client{
			Timeout: 1200 * time.Millisecond,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		},
		propostaSem: make(chan struct{}, 1),
	}
}

func (n *NoBlockchain) Cadeia() *Cadeia {
	return n.cadeia
}

// propoe um novo bloco contendo a transacao, coleta quorum de assinaturas
// Ed25519 dos validadores ativos, aplica localmente e propaga o bloco selado aos peers
func (n *NoBlockchain) SubmeterTransacao(tx Transacao) (Bloco, error) {
	return n.SubmeterTransacoes([]Transacao{tx})
}

func (n *NoBlockchain) SubmeterTransacoes(txs []Transacao) (Bloco, error) {
	if len(txs) == 0 {
		return Bloco{}, errors.New("nenhuma transacao informada")
	}

	// Serializa proposicoes concorrentes no mesmo no usando canal CSP
	n.propostaSem <- struct{}{}
	defer func() { <-n.propostaSem }()

	// Sincroniza antes de propor caso este no esteja atrasado apos uma queda
	n.SincronizarComPeers()

	cand, err := n.cadeia.CriarCandidato(txs, time.Now().Unix())
	if err != nil {
		return Bloco{}, err
	}

	// Coleta endossos concorrentemente de todos os peers
	type resPeer struct {
		empID string
		resp  RespostaEndosso
		ok    bool
	}
	ch := make(chan resPeer, len(n.peers))
	corpo, _ := json.Marshal(cand)

	for empID, baseURL := range n.peers {
		go func(id, url string) {
			r, err := n.httpClient.Post(url+"/blockchain/propor", "application/json", bytes.NewReader(corpo))
			if err != nil {
				ch <- resPeer{empID: id, ok: false}
				return
			}
			defer r.Body.Close()
			var res RespostaEndosso
			if json.NewDecoder(r.Body).Decode(&res) != nil || !res.Ok {
				ch <- resPeer{empID: id, ok: false}
				return
			}
			ch <- resPeer{empID: id, resp: res, ok: true}
		}(empID, baseURL)
	}

	for i := 0; i < len(n.peers); i++ {
		r := <-ch
		if !r.ok {
			continue
		}
		if cripto.Verificar(r.resp.Validador, []byte(cand.HashBloco), r.resp.Assinatura) {
			cand.Assinaturas[r.resp.Validador] = r.resp.Assinatura
		}
	}

	if len(cand.Assinaturas) < n.cadeia.Quorum() {
		return Bloco{}, fmt.Errorf("quorum nao atingido: %d/%d assinaturas validas", len(cand.Assinaturas), n.cadeia.Quorum())
	}

	// Aplica o bloco selado localmente antes do broadcast
	if err := n.cadeia.AplicarBloco(cand); err != nil {
		return Bloco{}, err
	}

	// propaga o bloco selado para os peers ativos
	// considerado a impotese de falha em peer isolado nao vai reverte o bloco selado
	corpoSelado, _ := json.Marshal(cand)
	done := make(chan struct{}, len(n.peers))
	for _, baseURL := range n.peers {
		go func(url string) {
			defer func() { done <- struct{}{} }()
			resp, err := n.httpClient.Post(url+"/blockchain/confirmar", "application/json", bytes.NewReader(corpoSelado))
			if err == nil {
				resp.Body.Close()
			}
		}(baseURL)
	}
	for i := 0; i < len(n.peers); i++ {
		<-done
	}

	return cand, nil
}

// consulta a cadeia dos peers, valida integralmente desde o Genesis eadota a maior cadeia criptograficamente valida
// a ideia é que aqui ocorrar a rejeição das cadeias adulteradas
func (n *NoBlockchain) SincronizarComPeers() bool {
	atualizou := false
	for empID, baseURL := range n.peers {
		resp, err := n.httpClient.Get(baseURL + "/blockchain/cadeia")
		if err != nil {
			continue
		}
		var cadeiaRemota []Bloco
		errDec := json.NewDecoder(resp.Body).Decode(&cadeiaRemota)
		resp.Body.Close()
		if errDec != nil || len(cadeiaRemota) == 0 {
			continue
		}

		sub, errVal := n.cadeia.TentarSubstituirCadeia(cadeiaRemota)
		if errVal != nil {
			fmt.Printf("[BLOCKCHAIN %s] Cadeia de %s rejeitada na sincronizacao: %v\n", n.empresaID, empID, errVal)
			continue
		}
		if sub {
			fmt.Printf("[BLOCKCHAIN %s] Cadeia sincronizada com %s (altura atual: %d)\n", n.empresaID, empID, len(cadeiaRemota)-1)
			atualizou = true
		}
	}
	return atualizou
}

// acopla os endpoints P2P e de auditoria da blockchain ao ServeMux existente
func (n *NoBlockchain) RegistrarRotasHTTP(mux *http.ServeMux) {
	// POST /blockchain/propor - valida bloco candidato e devolve assinatura Ed25519 do validador
	mux.HandleFunc("/blockchain/propor", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var cand Bloco
		if err := json.NewDecoder(r.Body).Decode(&cand); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		sig, err := n.cadeia.EndossarCandidato(cand)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(RespostaEndosso{
				Ok:        false,
				Validador: n.cadeia.PubKeyNo(),
				Msg:       err.Error(),
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(RespostaEndosso{
			Ok:         true,
			Validador:  n.cadeia.PubKeyNo(),
			Assinatura: sig,
		})
	})

	// POST /blockchain/confirmar — recebe bloco ja selado com quorum e anexa localmente
	mux.HandleFunc("/blockchain/confirmar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var b Bloco
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		err := n.cadeia.AplicarBloco(b)
		if err != nil {
			// Se o bloco tem indice a frente, dispara sync em background
			ultimo := n.cadeia.ObterUltimoBloco()
			if b.Indice > ultimo.Indice+1 {
				go n.SincronizarComPeers()
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(RespostaStatusBloco{Ok: false, Msg: err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(RespostaStatusBloco{Ok: true, Msg: "bloco aplicado"})
	})

	// GET /blockchain/cadeia — expoe a cadeia completa para sincronizacao e auditoria independente
	mux.HandleFunc("/blockchain/cadeia", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(n.cadeia.ObterCadeia())
	})

	// GET /blockchain/auditoria/conta?pubkey=...
	mux.HandleFunc("/blockchain/auditoria/conta", func(w http.ResponseWriter, r *http.Request) {
		pub := r.URL.Query().Get("pubkey")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"conta":     n.cadeia.ConsultarConta(pub),
			"reputacao": n.cadeia.ConsultarReputacao(pub),
		})
	})

	// GET /blockchain/auditoria/itinerario?id=...
	mux.HandleFunc("/blockchain/auditoria/itinerario", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		it, ok := n.cadeia.ConsultarItinerario(id)
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(RespostaStatusBloco{Ok: false, Msg: "itinerario nao encontrado"})
			return
		}
		_ = json.NewEncoder(w).Encode(it)
	})
}

// Cria, assinar com a chave do proprio no validador e submete uma transacao EMITIRCREDITO ao quorum do consorcio
func (n *NoBlockchain) EmitirCreditoComoValidador(destinoPubKey string, valorCentavos int64, motivo string) (Bloco, error) {
	if destinoPubKey == "" || valorCentavos <= 0 {
		return Bloco{}, errors.New("destino ou valor invalido")
	}
	payloadBytes, err := json.Marshal(PayloadEmitirCredito{
		DestinoPubKey: destinoPubKey,
		ValorCentavos: valorCentavos,
		Motivo:        motivo,
	})
	if err != nil {
		return Bloco{}, err
	}

	n.SincronizarComPeers()
	contaVal := n.cadeia.ConsultarConta(n.cadeia.chavesNo.PubKeyHex)
	tx := Transacao{
		Tipo:            TxEmitirCredito,
		RemetentePubKey: n.cadeia.chavesNo.PubKeyHex,
		Nonce:           contaVal.Nonce + 1,
		Timestamp:       time.Now().Unix(),
		Payload:         payloadBytes,
	}
	if err := tx.Assinar(n.cadeia.chavesNo.PrivKeyHex); err != nil {
		return Bloco{}, err
	}
	return n.SubmeterTransacao(tx)
}
