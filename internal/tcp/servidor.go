package tcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"
	"vumbora/internal/blockchain"
	"vumbora/internal/dominio"
	"vumbora/internal/roteamento"
)

// Envelopamento do protocolo
type Request struct {
	Op   string          `json:"op"`
	Data json.RawMessage `json:"data"` //payload especifico, desacopla o evelope do conteudo
}

// padronizar a resposta para cliente
type Response struct {
	//as variaveis aqui não precisa ser tão descritiva igual java, cuidado com o costume de liguagem
	Ok  bool            `json:"ok"`
	Msg string          `json:"msg"`
	Res json.RawMessage `json:"res,omitempty"`
}

// agrupar o listener
type Server struct {
	addr string
	m    *roteamento.GerenciadorCaronas
	bc   *blockchain.NoBlockchain
}

// apelido do servidor tcp.new
func NovoServidor(addr string, m *roteamento.GerenciadorCaronas) *Server {
	return &Server{
		addr: addr,
		m:    m,
	}
}

// servidor reset
// registra os endpoints HTTP exigidos para comunicacao entre servidores
func (srv *Server) NovoMuxREST() *http.ServeMux {
	mux := http.NewServeMux()

	// GET /consorcio/caronas data=YYYY-MM-DD
	mux.HandleFunc("/consorcio/caronas", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		dataFiltro := r.URL.Query().Get("data")
		var lamportRem uint64
		if tsStr := r.URL.Query().Get("lamportts"); tsStr != "" {
			lamportRem, _ = strconv.ParseUint(tsStr, 10, 64)
		}

		res := srv.m.ObterCaronasLocais(dataFiltro, lamportRem)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(res)
	})

	// POST /consorcio/reservas/preparar
	mux.HandleFunc("/consorcio/reservas/preparar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var req dominio.RestPrepareRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		res := srv.m.PreReservarLocal(req)
		w.Header().Set("Content-Type", "application/json")
		if res.Ok {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusConflict)
		}
		_ = json.NewEncoder(w).Encode(res)
	})

	// POST /consorcio/reservas/confirmar (Commit)
	mux.HandleFunc("/consorcio/reservas/confirmar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var req dominio.RestDecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		res := srv.m.ConfirmarReservaLocal(req)
		w.Header().Set("Content-Type", "application/json")
		if res.Ok {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusConflict)
		}
		_ = json.NewEncoder(w).Encode(res)
	})

	// POST /consorcio/reservas/abortar
	mux.HandleFunc("/consorcio/reservas/abortar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var req dominio.RestDecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		res := srv.m.AbortarReservaLocal(req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(res)
	})
	// POST /consorcio/reservas/cancelar (Cancelamento posterior pelo passageiro)
	mux.HandleFunc("/consorcio/reservas/cancelar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
			return
		}
		var req dominio.RestDecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "json invalido", http.StatusBadRequest)
			return
		}
		ok := srv.m.CancelarReserva(req.CaronaID, req.Origem, req.Destino, req.PassageiroID)
		w.Header().Set("Content-Type", "application/json")
		if ok {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusConflict)
		}
		_ = json.NewEncoder(w).Encode(dominio.RestStatusResponse{
			Ok:        ok,
			EmpresaID: srv.m.EmpresaID(),
		})
	})
	if srv.bc != nil {
		srv.bc.RegistrarRotasHTTP(mux)
	}
	return mux

}

// sobe o servidor HTTP para comunicacao entre as empresas
func (srv *Server) IniciarREST(httpAddr string) error {
	fmt.Printf("[REST] API do Consorcio (%s) escutando em %s\n", srv.m.EmpresaID(), httpAddr)
	return http.ListenAndServe(httpAddr, srv.NovoMuxREST())
}

// start no socket para começar as conexoes
func (srv *Server) Iniciar() error {
	l, err := net.Listen("tcp", srv.addr)
	if err != nil {
		return err
	}
	//defer fecha e garante que o socket esteja fechado no fin da função
	defer l.Close()
	fmt.Printf("[TCP] Servidor Vumbora escutando em %s\n", srv.addr)

	for {
		//laço de escuta contínuo aguardando conexões
		conn, err := l.Accept()
		if err != nil {
			fmt.Printf("Erro na conexao %s", err)
			continue
		}
		//criar uma goroutime somente para esse cliente
		go srv.handle(conn)
	}
}

// Dedolver os dados ao cliente
func (srv *Server) reply(conn net.Conn, res Response) {
	b, _ := json.Marshal(res)
	conn.Write(append(b, '\n'))
}

func (srv *Server) handle(conn net.Conn) {
	defer conn.Close() //liberação do descritor de arquivos

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		linha := scanner.Text()
		var request Request
		if err := json.Unmarshal([]byte(linha), &request); err != nil {
			srv.reply(conn, Response{Ok: false, Msg: "JSON malformatado"})
			continue
		}

		// testar se de erro fmt.Printf("[TCP] Comando recebido: %s\n", request.Op)

		//roteador de operacoes
		switch request.Op {
		//os bytes do RawMessage são desseralizados aqui para a struct especifica
		case "LOGIN":
			var p struct {
				Email string `json:"email"`
				Senha string `json:"senha"`
			}
			//json.Unmarshal vai verificar o dado e se tiver dado mal formado, tipo de dado incompativel ou faltar campo, vai retorna um erro
			//o servidor não derruba o goroutine, ele captura a falha e envia uma resposta estruturada, mantedo a conexão para proxima requisição
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados de login invalidos"})
				continue
			}

			if srv.m.Autenticar(p.Email, p.Senha) {
				srv.reply(conn, Response{Ok: true, Msg: "autenticado com sucesso"})
			} else {
				srv.reply(conn, Response{Ok: false, Msg: "senha incorreta"})
			}
		case "BUSCAR":
			var payload struct {
				Origem  string `json:"origem"`
				Destino string `json:"destino"`
				Data    string `json:"data"`
			}
			//converte Data para struct de Busca
			if err := json.Unmarshal(request.Data, &payload); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados de busca invalido"})
				continue
			}

			// Aceita tanto YYYY-MM-DD quanto RFC3339
			dt, err := time.Parse("2006-01-02", payload.Data)
			if err != nil {
				dt, err = time.Parse(time.RFC3339, payload.Data)
			}
			if err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "formato de data invalido, use DD-MM"})
				continue
			}

			itinerarios := srv.m.BuscarItinerarios(payload.Origem, payload.Destino, dt)
			resBytes, _ := json.Marshal(itinerarios)
			srv.reply(conn, Response{Ok: true, Msg: "busca concluida", Res: resBytes})

		case "RESERVAR":
			var payload struct {
				CaronaID     string                `json:"caronaid"`
				ItinerarioID string                `json:"itinerarioid"`
				Origem       string                `json:"origem"`
				Destino      string                `json:"destino"`
				PassageiroID string                `json:"passageiroid"`
				TxEscrow     *blockchain.Transacao `json:"tx_escrow,omitempty"`
			}
			//valida o formato e tipagem dos dados
			if err := json.Unmarshal(request.Data, &payload); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados da reserva invalido"})
				continue
			}
			idAlvo := payload.CaronaID
			if idAlvo == "" {
				idAlvo = payload.ItinerarioID
			}
			ok, msg := srv.m.ReservarComEscrow(idAlvo, payload.Origem, payload.Destino, payload.PassageiroID, payload.TxEscrow)
			srv.reply(conn, Response{Ok: ok, Msg: msg})
			if srv.m.Reservar(idAlvo, payload.Origem, payload.Destino, payload.PassageiroID) {
				srv.reply(conn, Response{Ok: true, Msg: "reserva confirmada"})
			} else { // verificação para inpedir do motorista fazer reserva em assento indisponivel
				srv.reply(conn, Response{Ok: false, Msg: "assento indisponivel"})
			}

		case "PUBLICAR":
			//struct anonima, mapear o json vindo do cliente
			var p struct {
				MotoristaID     string   `json:"motoristaid"`
				MotoristaPubKey string   `json:"motoristapubkey"`
				Data            string   `json:"data"`
				Preco           float64  `json:"preco"`
				Assentos        int      `json:"assentos"`
				Rota            []string `json:"rota"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados invalidos"})
				continue
			}

			dt, err := time.Parse("2006-01-02", p.Data)
			if err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "data invalida, use AAAA-MM-DD"})
				continue
			}

			//converter rota em trechos
			var trechos []dominio.TrechoCarona
			for i := 0; i < len(p.Rota)-1; i++ {
				trechos = append(trechos, dominio.TrechoCarona{
					CidadeOrigem:  p.Rota[i],
					CidadeDestino: p.Rota[i+1],
				})
			}
			c := dominio.Carona{
				MotoristaID:         p.MotoristaID,
				MotoristaPubKey:     p.MotoristaPubKey,
				DataPartida:         dt,
				ValorPorTrecho:      p.Preco,
				AssentosDisponiveis: p.Assentos,
				Trechos:             trechos,
			}
			// O monitor gera o ID e anexa a carona atomicamente via canal
			idGerado := srv.m.PublicarCarona(c)
			srv.reply(conn, Response{Ok: true, Msg: fmt.Sprintf("carona %s publicada com sucesso", idGerado)})

		case "MINHASCARONAS":
			var p struct {
				MotoristaID string `json:"motoristaid"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados invalidos"})
				continue
			}

			caronas := srv.m.ListarPorMotorista(p.MotoristaID)
			resBytes, _ := json.Marshal(caronas)
			srv.reply(conn, Response{Ok: true, Msg: "consulta realizada", Res: resBytes})
		case "MINHASVIAGENS":
			var p struct {
				PassageiroID string `json:"passageiroid"`
			}
			json.Unmarshal(request.Data, &p)
			viagens := srv.m.ListarPorPassageiro(p.PassageiroID)
			resBytes, _ := json.Marshal(viagens)
			srv.reply(conn, Response{Ok: true, Msg: "consulta realizada", Res: resBytes})
		case "CANCELAR":
			var p struct {
				CaronaID    string `json:"caronaid"`
				MotoristaID string `json:"motoristaid"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados invalidos"})
				continue
			}

			if srv.m.CancelarCarona(p.CaronaID, p.MotoristaID) {
				srv.reply(conn, Response{Ok: true, Msg: "carona cancelada com sucesso"})
			} else {
				srv.reply(conn, Response{Ok: false, Msg: "carona nao encontrada ou sem permissao"})
			}
		case "CANCELARTRECHO":
			var p struct {
				CaronaID    string `json:"caronaid"`
				MotoristaID string `json:"motoristaid"`
				Origem      string `json:"origem"`
				Destino     string `json:"destino"`
			}
			json.Unmarshal(request.Data, &p)
			if srv.m.CancelarTrecho(p.CaronaID, p.MotoristaID, p.Origem, p.Destino) {
				srv.reply(conn, Response{Ok: true, Msg: "trecho cancelado"})
			} else {
				srv.reply(conn, Response{Ok: false, Msg: "falha ao cancelar trecho"})
			}
		case "CANCELARRESERVA":
			var p struct {
				CaronaID     string `json:"caronaid"`
				Origem       string `json:"origem"`
				Destino      string `json:"destino"`
				PassageiroID string `json:"passageiroid"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados invalidos"})
				continue
			}

			if srv.m.CancelarReserva(p.CaronaID, p.Origem, p.Destino, p.PassageiroID) {
				srv.reply(conn, Response{Ok: true, Msg: "reserva cancelada com sucesso"})
			} else {
				srv.reply(conn, Response{Ok: false, Msg: "reserva nao encontrada"})
			}
		case "EMITIRCREDITO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				DestinoPubKey string `json:"destinopubkey"`
				ValorCentavos int64  `json:"valorcentavos"`
				Motivo        string `json:"motivo"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados de credito invalidos"})
				continue
			}
			bloco, err := srv.bc.EmitirCreditoComoValidador(p.DestinoPubKey, p.ValorCentavos, p.Motivo)
			if err != nil {
				srv.reply(conn, Response{Ok: false, Msg: err.Error()})
				continue
			}
			resBytes, _ := json.Marshal(bloco)
			srv.reply(conn, Response{Ok: true, Msg: "creditos emitidos no ledger", Res: resBytes})

		case "SALDO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				PubKey string `json:"pubkey"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil || p.PubKey == "" {
				srv.reply(conn, Response{Ok: false, Msg: "pubkey obrigatoria"})
				continue
			}
			conta := srv.bc.Cadeia().ConsultarConta(p.PubKey)
			resBytes, _ := json.Marshal(conta)
			srv.reply(conn, Response{Ok: true, Msg: "consulta de saldo realizada", Res: resBytes})

		case "CONCLUIR_VIAGEM", "AVALIAR", "OCORRENCIA":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var tx blockchain.Transacao
			if err := json.Unmarshal(request.Data, &tx); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "transacao assinada invalida"})
				continue
			}
			bloco, err := srv.bc.SubmeterTransacao(tx)
			if err != nil {
				srv.reply(conn, Response{Ok: false, Msg: err.Error()})
				continue
			}
			resBytes, _ := json.Marshal(bloco)
			srv.reply(conn, Response{Ok: true, Msg: fmt.Sprintf("operacao %s selada no bloco %d", request.Op, bloco.Indice), Res: resBytes})

		case "CANCELAR_ITINERARIO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				Tx           blockchain.Transacao `json:"tx"`
				PassageiroID string               `json:"passageiroid"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "dados de cancelamento invalidos"})
				continue
			}
			var payCanc blockchain.PayloadCancelarItinerario
			if err := json.Unmarshal(p.Tx.Payload, &payCanc); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "payload de cancelamento invalido"})
				continue
			}
			// Consulta trechos antes do cancelamento para liberar assentos apos consenso
			itinAntes, existe := srv.bc.Cadeia().ConsultarItinerario(payCanc.ItinerarioID)
			bloco, err := srv.bc.SubmeterTransacao(p.Tx)
			if err != nil {
				srv.reply(conn, Response{Ok: false, Msg: err.Error()})
				continue
			}
			if existe && p.PassageiroID != "" {
				for _, tr := range itinAntes.Trechos {
					_ = srv.m.CancelarReserva(tr.CaronaID, tr.Origem, tr.Destino, p.PassageiroID)
				}
			}
			resBytes, _ := json.Marshal(bloco)
			srv.reply(conn, Response{Ok: true, Msg: fmt.Sprintf("cancelamento aplicado pela rede no bloco %d", bloco.Indice), Res: resBytes})

		case "REPUTACAO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				PubKey string `json:"pubkey"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil || p.PubKey == "" {
				srv.reply(conn, Response{Ok: false, Msg: "pubkey obrigatoria"})
				continue
			}
			regs := srv.bc.Cadeia().ConsultarReputacao(p.PubKey)
			resBytes, _ := json.Marshal(regs)
			srv.reply(conn, Response{Ok: true, Msg: "reputacao consultada", Res: resBytes})

		case "MEUS_ITINERARIOS":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				PubKey string `json:"pubkey"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil || p.PubKey == "" {
				srv.reply(conn, Response{Ok: false, Msg: "pubkey obrigatoria"})
				continue
			}
			lista := srv.bc.Cadeia().ListarItinerariosPorUsuario(p.PubKey)
			resBytes, _ := json.Marshal(lista)
			srv.reply(conn, Response{Ok: true, Msg: "itinerarios consultados", Res: resBytes})

		case "AUDITAR_ITINERARIO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				ItinerarioID string `json:"itinerarioid"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil || p.ItinerarioID == "" {
				srv.reply(conn, Response{Ok: false, Msg: "itinerarioid obrigatorio"})
				continue
			}
			itin, ok := srv.bc.Cadeia().ConsultarItinerario(p.ItinerarioID)
			if !ok {
				srv.reply(conn, Response{Ok: false, Msg: "itinerario nao encontrado no ledger"})
				continue
			}
			resBytes, _ := json.Marshal(itin)
			srv.reply(conn, Response{Ok: true, Msg: "auditoria de itinerario concluida", Res: resBytes})

		case "AUDITARCADEIA":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			cadeia := srv.bc.Cadeia().ObterCadeia()
			resBytes, _ := json.Marshal(cadeia)
			srv.reply(conn, Response{Ok: true, Msg: fmt.Sprintf("cadeia com %d blocos", len(cadeia)), Res: resBytes})

		case "ADULTERARDEMO":
			if srv.bc == nil {
				srv.reply(conn, Response{Ok: false, Msg: "blockchain inativa neste servidor"})
				continue
			}
			var p struct {
				IndiceBloco    uint64 `json:"indicebloco"`
				RecalcularHash bool   `json:"recalcularhash"`
			}
			if err := json.Unmarshal(request.Data, &p); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: "parametros invalidos"})
				continue
			}
			if err := srv.bc.Cadeia().AdulterarHistoricoLocal(p.IndiceBloco, p.RecalcularHash); err != nil {
				srv.reply(conn, Response{Ok: false, Msg: err.Error()})
				continue
			}
			srv.reply(conn, Response{Ok: true, Msg: fmt.Sprintf("bloco %d adulterado localmente (demo)", p.IndiceBloco)})
		case "PING":
			srv.reply(conn, Response{Ok: true, Msg: "PONG"})
		default:
			srv.reply(conn, Response{Ok: false, Msg: "opção indiponivel"})

		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Printf("[TCP] Erro na conexao com cliente: %v\n", err)
	}
}

// Acopla o no da blockchain ao servidor TCP/REST
func (srv *Server) VincularBlockchain(bc *blockchain.NoBlockchain) {
	srv.bc = bc
	srv.m.VincularBlockchain(bc)
}
