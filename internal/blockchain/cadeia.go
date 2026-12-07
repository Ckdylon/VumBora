package blockchain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"vumbora/internal/cripto"
)

const (
	timestampGenesis int64 = 1700000000
	hashZeroGenesis        = "0000000000000000000000000000000000000000000000000000000000000000"
)

// Mensagens CSP do monitorLedger

type reqCriarCandidato struct {
	txs  []Transacao
	ts   int64
	resp chan resBloco
}

type reqEndossarCandidato struct {
	bloco Bloco
	resp  chan resAssinatura
}

type reqAplicarBloco struct {
	bloco Bloco
	resp  chan error
}

type reqSubstituirCadeia struct {
	cadeia []Bloco
	resp   chan resSubstituicao
}

type reqObterCadeia struct {
	resp chan []Bloco
}

type reqObterUltimo struct {
	resp chan Bloco
}

type reqConsultarConta struct {
	pubKey string
	resp   chan Conta
}

type reqConsultarItinerario struct {
	itinerarioID string
	resp         chan resItinerario
}

type reqConsultarReputacao struct {
	pubKey string
	resp   chan []RegistroReputacao
}

type reqAdulterar struct {
	indiceBloco    uint64
	recalcularHash bool
	resp           chan error
}

type resBloco struct {
	bloco Bloco
	err   error
}

type resAssinatura struct {
	assinatura string
	err        error
}

type resSubstituicao struct {
	substituiu bool
	err        error
}

type resItinerario struct {
	itin   ItinerarioLedger
	existe bool
}

type reqListarItinerarios struct {
	pubKey string
	resp   chan []ItinerarioLedger
}

// agrupa os parametros de inicializacao do ledger de um no validador
type ConfigCadeia struct {
	EmpresaID     string
	ChavesNo      cripto.ParChaves
	Validadores   []string // lista de PubKeyHex de todas as empresas do consorcio
	ArquivoCadeia string
}

// gerencia o ledger local por meio do monitorLedger
type Cadeia struct {
	empresaID     string
	chavesNo      cripto.ParChaves
	validadores   []string
	quorum        int
	arquivoCadeia string

	criarCandidatoChan   chan reqCriarCandidato
	endossarChan         chan reqEndossarCandidato
	aplicarBlocoChan     chan reqAplicarBloco
	substituirCadeiaChan chan reqSubstituirCadeia
	obterCadeiaChan      chan reqObterCadeia
	obterUltimoChan      chan reqObterUltimo
	consultarContaChan   chan reqConsultarConta
	consultarItinChan    chan reqConsultarItinerario
	consultarRepChan     chan reqConsultarReputacao
	adulterarChan        chan reqAdulterar
	listarItinsChan      chan reqListarItinerarios
}

// inicializa o Bloco Genesis ou carrega do disco validando tudo e sobe o monitorLedger
func NovaCadeia(cfg ConfigCadeia) (*Cadeia, error) {
	if len(cfg.Validadores) == 0 {
		return nil, errors.New("lista de validadores nao pode ser vazia")
	}
	quorum := (len(cfg.Validadores) / 2) + 1

	c := &Cadeia{
		empresaID:            cfg.EmpresaID,
		chavesNo:             cfg.ChavesNo,
		validadores:          append([]string(nil), cfg.Validadores...),
		quorum:               quorum,
		arquivoCadeia:        cfg.ArquivoCadeia,
		criarCandidatoChan:   make(chan reqCriarCandidato, 64),
		endossarChan:         make(chan reqEndossarCandidato, 64),
		aplicarBlocoChan:     make(chan reqAplicarBloco, 64),
		substituirCadeiaChan: make(chan reqSubstituirCadeia, 16),
		obterCadeiaChan:      make(chan reqObterCadeia, 64),
		obterUltimoChan:      make(chan reqObterUltimo, 64),
		consultarContaChan:   make(chan reqConsultarConta, 64),
		consultarItinChan:    make(chan reqConsultarItinerario, 64),
		consultarRepChan:     make(chan reqConsultarReputacao, 64),
		adulterarChan:        make(chan reqAdulterar, 8),
		listarItinsChan:      make(chan reqListarItinerarios, 64),
	}

	blocosIniciais, estadoInicial := c.carregarOuCriarGenesis()
	go c.monitorLedger(blocosIniciais, estadoInicial)
	return c, nil
}

// gera o bloco 0 deterministico e identico em todos os nos do consorcio
func CriarBlocoGenesis() Bloco {
	b := Bloco{
		Indice:       0,
		Timestamp:    timestampGenesis,
		HashAnterior: hashZeroGenesis,
		Proponente:   "GENESIS",
		Transacoes:   []Transacao{},
		Assinaturas:  map[string]string{},
	}
	h, _ := b.CalcularHash()
	b.HashBloco = h
	return b
}

func (c *Cadeia) Quorum() int {
	return c.quorum
}

func (c *Cadeia) PubKeyNo() string {
	return c.chavesNo.PubKeyHex
}

func (c *Cadeia) carregarOuCriarGenesis() ([]Bloco, *EstadoMundial) {
	genesis := CriarBlocoGenesis()
	estado := NovoEstadoMundial(c.validadores)

	if c.arquivoCadeia != "" {
		if raw, err := os.ReadFile(c.arquivoCadeia); err == nil {
			var salvos []Bloco
			if json.Unmarshal(raw, &salvos) == nil && len(salvos) > 0 {
				if estValidado, errVal := ValidarCadeiaCompleta(salvos, c.validadores, c.quorum); errVal == nil {
					return salvos, estValidado
				}
				fmt.Printf("[BLOCKCHAIN %s] AVISO: cadeia em disco corrompida/adulterada; reiniciando do Genesis para sincronizar.\n", c.empresaID)
			}
		}
	}

	blocos := []Bloco{genesis}
	c.persistirAtomico(blocos)
	return blocos, estado
}

func (c *Cadeia) persistirAtomico(blocos []Bloco) {
	if c.arquivoCadeia == "" {
		return
	}
	b, err := json.MarshalIndent(blocos, "", "  ")
	if err != nil {
		return
	}
	tmp := c.arquivoCadeia + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		_ = os.Rename(tmp, c.arquivoCadeia)
	}
}

func (c *Cadeia) monitorLedger(blocos []Bloco, estado *EstadoMundial) {
	for {
		select {
		case req := <-c.criarCandidatoChan:
			ultimo := blocos[len(blocos)-1]
			// Valida todas as transacoes em copia antes de montar o candidato
			estadoTeste := estado.Clonar()
			var errTx error
			for _, tx := range req.txs {
				if err := estadoTeste.AplicarTransacao(tx, req.ts); err != nil {
					errTx = err
					break
				}
			}
			if errTx != nil {
				req.resp <- resBloco{err: errTx}
				continue
			}

			cand := Bloco{
				Indice:       ultimo.Indice + 1,
				Timestamp:    req.ts,
				HashAnterior: ultimo.HashBloco,
				Proponente:   c.chavesNo.PubKeyHex,
				Transacoes:   append([]Transacao(nil), req.txs...),
				Assinaturas:  make(map[string]string),
			}
			h, err := cand.CalcularHash()
			if err != nil {
				req.resp <- resBloco{err: err}
				continue
			}
			cand.HashBloco = h
			sig, err := cripto.Assinar(c.chavesNo.PrivKeyHex, []byte(h))
			if err != nil {
				req.resp <- resBloco{err: err}
				continue
			}
			cand.Assinaturas[c.chavesNo.PubKeyHex] = sig
			req.resp <- resBloco{bloco: cand}

		case req := <-c.endossarChan:
			ultimo := blocos[len(blocos)-1]
			if err := validarBlocoSobreEstado(req.bloco, ultimo, estado, 1, false); err != nil {
				req.resp <- resAssinatura{err: err}
				continue
			}
			// Exige assinatura valida do proprio proponente no candidato.
			sigProp, ok := req.bloco.Assinaturas[req.bloco.Proponente]
			if !ok || !cripto.Verificar(req.bloco.Proponente, []byte(req.bloco.HashBloco), sigProp) {
				req.resp <- resAssinatura{err: errors.New("assinatura do proponente ausente ou invalida")}
				continue
			}
			sigLocal, err := cripto.Assinar(c.chavesNo.PrivKeyHex, []byte(req.bloco.HashBloco))
			if err != nil {
				req.resp <- resAssinatura{err: err}
				continue
			}
			req.resp <- resAssinatura{assinatura: sigLocal}

		case req := <-c.aplicarBlocoChan:
			ultimo := blocos[len(blocos)-1]
			//Isso, se o bloco identico ja esta no topo, aceita sem duplicar
			if req.bloco.Indice == ultimo.Indice && req.bloco.HashBloco == ultimo.HashBloco {
				req.resp <- nil
				continue
			}
			estadoNovo := estado.Clonar()
			if err := validarBlocoSobreEstado(req.bloco, ultimo, estadoNovo, c.quorum, true); err != nil {
				req.resp <- err
				continue
			}
			blocos = append(blocos, clonarBloco(req.bloco))
			estado = estadoNovo
			c.persistirAtomico(blocos)
			req.resp <- nil

		case req := <-c.substituirCadeiaChan:
			if len(req.cadeia) <= len(blocos) {
				req.resp <- resSubstituicao{substituiu: false}
				continue
			}
			estadoNovo, err := ValidarCadeiaCompleta(req.cadeia, c.validadores, c.quorum)
			if err != nil {
				req.resp <- resSubstituicao{substituiu: false, err: err}
				continue
			}
			nova := make([]Bloco, len(req.cadeia))
			for i, b := range req.cadeia {
				nova[i] = clonarBloco(b)
			}
			blocos = nova
			estado = estadoNovo
			c.persistirAtomico(blocos)
			req.resp <- resSubstituicao{substituiu: true}

		case req := <-c.obterCadeiaChan:
			copia := make([]Bloco, len(blocos))
			for i, b := range blocos {
				copia[i] = clonarBloco(b)
			}
			req.resp <- copia

		case req := <-c.obterUltimoChan:
			req.resp <- clonarBloco(blocos[len(blocos)-1])

		case req := <-c.consultarContaChan:
			if conta, ok := estado.Contas[req.pubKey]; ok {
				req.resp <- *conta
			} else {
				req.resp <- Conta{PubKey: req.pubKey}
			}

		case req := <-c.consultarItinChan:
			if it, ok := estado.Itinerarios[req.itinerarioID]; ok {
				itCopy := *it
				itCopy.Trechos = append([]TrechoEscrow(nil), it.Trechos...)
				req.resp <- resItinerario{itin: itCopy, existe: true}
			} else {
				req.resp <- resItinerario{existe: false}
			}

		case req := <-c.consultarRepChan:
			regs := estado.Reputacao[req.pubKey]
			copia := make([]RegistroReputacao, len(regs))
			copy(copia, regs)
			req.resp <- copia

		case req := <-c.adulterarChan:
			if req.indiceBloco == 0 || int(req.indiceBloco) >= len(blocos) {
				req.resp <- errors.New("indice de bloco invalido para adulteracao")
				continue
			}
			b := &blocos[req.indiceBloco]
			if len(b.Transacoes) == 0 {
				req.resp <- errors.New("bloco selecionado nao contem transacoes")
				continue
			}
			// Simula adulteracao miliciosa do payload historico (ex: alterar nota ou valor)
			payloadStr := string(b.Transacoes[0].Payload)
			if strings.Contains(payloadStr, `"nota":`) {
				b.Transacoes[0].Payload = json.RawMessage(strings.Replace(payloadStr, `"nota":1`, `"nota":5`, 1))
			} else {
				b.Transacoes[0].Payload = json.RawMessage(`{"adulterado":true}`)
			}
			if req.recalcularHash {
				// Mesmo recalculando o hash localmente e assinando com a propria chave, o no atacante nao consegue forjar a assinatura Ed25519 dos demais validadores
				if novoHash, err := b.CalcularHash(); err == nil {
					b.HashBloco = novoHash
					if sig, err := cripto.Assinar(c.chavesNo.PrivKeyHex, []byte(novoHash)); err == nil {
						b.Assinaturas[c.chavesNo.PubKeyHex] = sig
					}
				}
			}
			c.persistirAtomico(blocos)
			req.resp <- nil

		case req := <-c.listarItinsChan:
			var lista []ItinerarioLedger
			for _, it := range estado.Itinerarios {
				if ehParticipanteItinerario(it, req.pubKey) {
					itCopy := *it
					itCopy.Trechos = append([]TrechoEscrow(nil), it.Trechos...)
					lista = append(lista, itCopy)
				}
			}
			sort.Slice(lista, func(i, j int) bool {
				return lista[i].ItinerarioID < lista[j].ItinerarioID
			})
			req.resp <- lista
		}
	}
}

// verifica Genesis, encadeamento SHA-256, quorum Ed25519 e reexecucao de todas as TXs
func ValidarCadeiaCompleta(cadeia []Bloco, validadores []string, quorum int) (*EstadoMundial, error) {
	if len(cadeia) == 0 {
		return nil, errors.New("cadeia vazia")
	}
	genesisEsperado := CriarBlocoGenesis()
	if cadeia[0].Indice != 0 || cadeia[0].HashBloco != genesisEsperado.HashBloco {
		return nil, errors.New("bloco genesis divergente")
	}

	estado := NovoEstadoMundial(validadores)
	for i := 1; i < len(cadeia); i++ {
		if err := validarBlocoSobreEstado(cadeia[i], cadeia[i-1], estado, quorum, true); err != nil {
			return nil, fmt.Errorf("bloco %d invalido: %w", cadeia[i].Indice, err)
		}
	}
	return estado, nil
}

// valida integridade criptografica, quorum e aplica transacoes em estadoAlvo
// Quando aplicarNoEstado e false, usa copia descartavel
func validarBlocoSobreEstado(b Bloco, anterior Bloco, estadoAlvo *EstadoMundial, quorumMinimo int, aplicarNoEstado bool) error {
	if b.Indice != anterior.Indice+1 {
		return fmt.Errorf("indice fora de sequencia: esperado %d, recebido %d", anterior.Indice+1, b.Indice)
	}
	if b.HashAnterior != anterior.HashBloco {
		return errors.New("hashanterior divergente do topo local")
	}
	if !estadoAlvo.Validadores[b.Proponente] {
		return errors.New("proponente nao e validador autorizado do consorcio")
	}

	hashCalculado, err := b.CalcularHash()
	if err != nil {
		return err
	}
	if hashCalculado != b.HashBloco {
		return errors.New("hash do bloco divergente do conteudo (possivel adulteracao)")
	}

	assinaturasValidas := 0
	for pubKey, sig := range b.Assinaturas {
		if !estadoAlvo.Validadores[pubKey] {
			continue
		}
		if cripto.Verificar(pubKey, []byte(b.HashBloco), sig) {
			assinaturasValidas++
		}
	}
	if assinaturasValidas < quorumMinimo {
		return fmt.Errorf("quorum insuficiente: %d assinaturas validas, minimo exigido %d", assinaturasValidas, quorumMinimo)
	}

	alvo := estadoAlvo
	if !aplicarNoEstado {
		alvo = estadoAlvo.Clonar()
	}
	for idx, tx := range b.Transacoes {
		if err := alvo.AplicarTransacao(tx, b.Timestamp); err != nil {
			return fmt.Errorf("transacao %d (%s) rejeitada: %w", idx, tx.Tipo, err)
		}
	}
	return nil
}

func clonarBloco(b Bloco) Bloco {
	copia := b
	copia.Transacoes = append([]Transacao(nil), b.Transacoes...)
	copia.Assinaturas = make(map[string]string, len(b.Assinaturas))
	for k, v := range b.Assinaturas {
		copia.Assinaturas[k] = v
	}
	return copia
}

//API publica CSP da Cadeia

func (c *Cadeia) CriarCandidato(txs []Transacao, ts int64) (Bloco, error) {
	resp := make(chan resBloco)
	c.criarCandidatoChan <- reqCriarCandidato{txs: txs, ts: ts, resp: resp}
	r := <-resp
	return r.bloco, r.err
}

func (c *Cadeia) EndossarCandidato(b Bloco) (string, error) {
	resp := make(chan resAssinatura)
	c.endossarChan <- reqEndossarCandidato{bloco: b, resp: resp}
	r := <-resp
	return r.assinatura, r.err
}

func (c *Cadeia) AplicarBloco(b Bloco) error {
	resp := make(chan error)
	c.aplicarBlocoChan <- reqAplicarBloco{bloco: b, resp: resp}
	return <-resp
}

func (c *Cadeia) TentarSubstituirCadeia(cadeia []Bloco) (bool, error) {
	resp := make(chan resSubstituicao)
	c.substituirCadeiaChan <- reqSubstituirCadeia{cadeia: cadeia, resp: resp}
	r := <-resp
	return r.substituiu, r.err
}

func (c *Cadeia) ObterCadeia() []Bloco {
	resp := make(chan []Bloco)
	c.obterCadeiaChan <- reqObterCadeia{resp: resp}
	return <-resp
}

func (c *Cadeia) ObterUltimoBloco() Bloco {
	resp := make(chan Bloco)
	c.obterUltimoChan <- reqObterUltimo{resp: resp}
	return <-resp
}

func (c *Cadeia) ConsultarConta(pubKey string) Conta {
	resp := make(chan Conta)
	c.consultarContaChan <- reqConsultarConta{pubKey: pubKey, resp: resp}
	return <-resp
}

func (c *Cadeia) ConsultarItinerario(itinerarioID string) (ItinerarioLedger, bool) {
	resp := make(chan resItinerario)
	c.consultarItinChan <- reqConsultarItinerario{itinerarioID: itinerarioID, resp: resp}
	r := <-resp
	return r.itin, r.existe
}

func (c *Cadeia) ConsultarReputacao(pubKey string) []RegistroReputacao {
	resp := make(chan []RegistroReputacao)
	c.consultarRepChan <- reqConsultarReputacao{pubKey: pubKey, resp: resp}
	return <-resp
}

// altera deliberadamente um bloco local para demonstrar na arguicao que a rede rejeita automaticamente o historico corrompido
func (c *Cadeia) AdulterarHistoricoLocal(indiceBloco uint64, recalcularHash bool) error {
	resp := make(chan error)
	c.adulterarChan <- reqAdulterar{indiceBloco: indiceBloco, recalcularHash: recalcularHash, resp: resp}
	return <-resp
}

func (c *Cadeia) ListarItinerariosPorUsuario(pubKey string) []ItinerarioLedger {
	resp := make(chan []ItinerarioLedger)
	c.listarItinsChan <- reqListarItinerarios{pubKey: pubKey, resp: resp}
	return <-resp
}
