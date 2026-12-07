package blockchain

import (
	"encoding/json"
	"errors"
	"vumbora/internal/cripto"
)

type TipoTransacao string

const (
	TxEmitirCredito       TipoTransacao = "EMITIRCREDITO"
	TxReservarEscrow      TipoTransacao = "RESERVARESCROW"
	TxConcluirViagem      TipoTransacao = "CONCLUIRVIAGEM"
	TxCancelarItinerario  TipoTransacao = "CANCELARITINERARIO"
	TxAvaliar             TipoTransacao = "AVALIAR"
	TxRegistrarOcorrencia TipoTransacao = "REGISTRAROCORRENCIA"
)

type StatusItinerario string

const (
	StatusConfirmado StatusItinerario = "CONFIRMADO"
	StatusConcluido  StatusItinerario = "CONCLUIDO"
	StatusCancelado  StatusItinerario = "CANCELADO"
)

type TipoReputacao string

const (
	RepAvaliacao             TipoReputacao = "AVALIACAO"
	RepAusenciaEmbarque      TipoReputacao = "AUSENCIAEMBARQUE"
	RepCancelamentoTardio    TipoReputacao = "CANCELAMENTOTARDIO"
	RepCancelamentoMotorista TipoReputacao = "CANCELAMENTOMOTORISTA"
	RepDenuncia              TipoReputacao = "DENUNCIA"
)

// representa uma operacao assinada criptograficamente na origem pelo usuario ou validador
type Transacao struct {
	ID              string          `json:"id"`
	Tipo            TipoTransacao   `json:"tipo"`
	RemetentePubKey string          `json:"remetentepubkey"`
	Nonce           uint64          `json:"nonce"`
	Timestamp       int64           `json:"timestamp"`
	Payload         json.RawMessage `json:"payload"`
	Assinatura      string          `json:"assinatura"`
}

// isola os campos imutaveis usados no calculo do ID e da assinatura Ed25519
type corpoAssinavelTX struct {
	Tipo            TipoTransacao   `json:"tipo"`
	RemetentePubKey string          `json:"remetentepubkey"`
	Nonce           uint64          `json:"nonce"`
	Timestamp       int64           `json:"timestamp"`
	Payload         json.RawMessage `json:"payload"`
}

// serializa de forma deterministica os campos assinados da transacao
func (tx Transacao) BytesAssinaveis() ([]byte, error) {
	corpo := corpoAssinavelTX{
		Tipo:            tx.Tipo,
		RemetentePubKey: tx.RemetentePubKey,
		Nonce:           tx.Nonce,
		Timestamp:       tx.Timestamp,
		Payload:         tx.Payload,
	}
	return json.Marshal(corpo)
}

// retorna o SHA-256 deterministico do conteudo assinavel da transacao
func (tx Transacao) CalcularID() (string, error) {
	b, err := tx.BytesAssinaveis()
	if err != nil {
		return "", err
	}
	return cripto.HashSHA256Hex(b), nil
}

// preenche o ID e a assinatura Ed25519 da transacao
func (tx *Transacao) Assinar(privKeyHex string) error {
	b, err := tx.BytesAssinaveis()
	if err != nil {
		return err
	}
	tx.ID = cripto.HashSHA256Hex(b)
	sig, err := cripto.Assinar(privKeyHex, b)
	if err != nil {
		return err
	}
	tx.Assinatura = sig
	return nil
}

// confirma integridade do ID e autenticidade criptografica do remetente
func (tx Transacao) ValidarAssinatura() error {
	b, err := tx.BytesAssinaveis()
	if err != nil {
		return err
	}
	if cripto.HashSHA256Hex(b) != tx.ID {
		return errors.New("hash/ID da transacao divergente do payload")
	}
	if !cripto.Verificar(tx.RemetentePubKey, b, tx.Assinatura) {
		return errors.New("assinatura criptografica da transacao invalida")
	}
	return nil
}

//Payloads das transacoes

type PayloadEmitirCredito struct {
	DestinoPubKey string `json:"destinopubkey"`
	ValorCentavos int64  `json:"valorcentavos"`
	Motivo        string `json:"motivo"`
}

type TrechoEscrow struct {
	EmpresaID       string `json:"empresaid"`
	CaronaID        string `json:"caronaid"`
	MotoristaID     string `json:"motoristaid,omitempty"`
	MotoristaPubKey string `json:"motoristapubkey"`
	Origem          string `json:"origem"`
	Destino         string `json:"destino"`
	ValorCentavos   int64  `json:"valorcentavos"`
}

type PayloadReservarEscrow struct {
	ItinerarioID string         `json:"itinerarioid"`
	PassageiroID string         `json:"passageiroid,omitempty"`
	DataPartida  int64          `json:"datapartida"` // Unix timestamp em segundos
	Trechos      []TrechoEscrow `json:"trechos"`
}

type PayloadConcluirViagem struct {
	ItinerarioID string `json:"itinerarioid"`
}

type PayloadCancelarItinerario struct {
	ItinerarioID string `json:"itinerarioid"`
	Motivo       string `json:"motivo"`
}

type PayloadAvaliar struct {
	ItinerarioID string `json:"itinerarioid"`
	AlvoPubKey   string `json:"alvopubkey"`
	Nota         int    `json:"nota"` // 1 a 5
	Comentario   string `json:"comentario"`
}

type PayloadRegistrarOcorrencia struct {
	ItinerarioID string        `json:"itinerarioid"`
	AlvoPubKey   string        `json:"alvopubkey"`
	Tipo         TipoReputacao `json:"tipo"` //ausencia de embarue ou denuncia
	Descricao    string        `json:"descricao"`
}

//estrutura dos blocos

// representa uma unidade imutavel selada por quorum de validadores do consorcio
type Bloco struct {
	Indice       uint64            `json:"indice"`
	Timestamp    int64             `json:"timestamp"`
	HashAnterior string            `json:"hashanterior"`
	Proponente   string            `json:"proponente"` // PubKeyHex do no validador proponente
	Transacoes   []Transacao       `json:"transacoes"`
	HashBloco    string            `json:"hashbloco"`
	Assinaturas  map[string]string `json:"assinaturas"` // map[ValidadorPubKeyHex]AssinaturaHex sobre HashBloco
}

type corpoHashBloco struct {
	Indice       uint64      `json:"indice"`
	Timestamp    int64       `json:"timestamp"`
	HashAnterior string      `json:"hashanterior"`
	Proponente   string      `json:"proponente"`
	Transacoes   []Transacao `json:"transacoes"`
}

// retorna o SHA-256 deterministico do bloco, excluindo o mapa de assinaturas de validadores
func (b Bloco) CalcularHash() (string, error) {
	txs := b.Transacoes
	if txs == nil {
		txs = []Transacao{}
	}
	corpo := corpoHashBloco{
		Indice:       b.Indice,
		Timestamp:    b.Timestamp,
		HashAnterior: b.HashAnterior,
		Proponente:   b.Proponente,
		Transacoes:   txs,
	}
	raw, err := json.Marshal(corpo)
	if err != nil {
		return "", err
	}
	return cripto.HashSHA256Hex(raw), nil
}

//estrutura de estado mundial

type Conta struct {
	PubKey          string `json:"pubkey"`
	SaldoDisponivel int64  `json:"saldodisponivel"`
	SaldoBloqueado  int64  `json:"saldobloqueado"`
	Nonce           uint64 `json:"nonce"`
}

type ItinerarioLedger struct {
	ItinerarioID     string           `json:"itinerarioid"`
	PassageiroID     string           `json:"passageiroid,omitempty"`
	PassageiroPubKey string           `json:"passageiropubkey"`
	DataPartida      int64            `json:"datapartida"`
	Trechos          []TrechoEscrow   `json:"trechos"`
	ValorTotal       int64            `json:"valortotal"`
	Status           StatusItinerario `json:"status"`
	ValorEstornado   int64            `json:"valorestornado,omitempty"`
	ValorRepassado   int64            `json:"valor_repassado,omitempty"`
	CanceladoPor     string           `json:"cancelado_por,omitempty"`
	TxConfirmacaoID  string           `json:"tx_confirmacao_id"`
	TxEncerramentoID string           `json:"tx_encerramento_id,omitempty"`
}

type RegistroReputacao struct {
	ID           string        `json:"id"`
	ItinerarioID string        `json:"itinerarioid"`
	AlvoPubKey   string        `json:"alvopubkey"`
	AutorPubKey  string        `json:"autor_pubkey"`
	Tipo         TipoReputacao `json:"tipo"`
	Nota         int           `json:"nota,omitempty"`
	Descricao    string        `json:"descricao"`
	Timestamp    int64         `json:"timestamp"`
}
