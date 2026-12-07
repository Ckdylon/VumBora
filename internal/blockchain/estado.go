//implemetar a questao da taxa de atraso iguail no uber e 99, uma parte extra interessante
//criar um clone inteiro do usuario antes da trasação porque se houver falhas, o estado original permanece

package blockchain

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// define 24 horas antes da partida para estorno integral
	JanelaCancelamentoGratuitoSeg int64 = 24 * 3600
	// define 30% de retencao em cancelamento tardio pelo passageiro
	PercentualMultaCancelamentoTardio int64 = 30
)

// representa o estado certo reconstruido a partir dos blocos validos
type EstadoMundial struct {
	Validadores       map[string]bool                `json:"validadores"` // PubKeyHex -> autorizado
	Contas            map[string]*Conta              `json:"contas"`
	Itinerarios       map[string]*ItinerarioLedger   `json:"itinerarios"`
	Reputacao         map[string][]RegistroReputacao `json:"reputacao"`
	AvaliacoesFeitas  map[string]bool                `json:"avaliacoesfeitas"`  // chave: itin|autor|alvo
	OcorrenciasFeitas map[string]bool                `json:"ocorrenciasfeitas"` // chave: itin|tipo|autor|alvo
}

// inicializa o estado a partir do conjunto de validadores do Genesis
func NovoEstadoMundial(validadores []string) *EstadoMundial {
	vals := make(map[string]bool, len(validadores))
	for _, v := range validadores {
		vals[v] = true
	}
	return &EstadoMundial{
		Validadores:       vals,
		Contas:            make(map[string]*Conta),
		Itinerarios:       make(map[string]*ItinerarioLedger),
		Reputacao:         make(map[string][]RegistroReputacao),
		AvaliacoesFeitas:  make(map[string]bool),
		OcorrenciasFeitas: make(map[string]bool),
	}
}

// realiza copia profunda do estado para validacao especulativa de blocos candidatos
func (e *EstadoMundial) Clonar() *EstadoMundial {
	copia := &EstadoMundial{
		Validadores:       make(map[string]bool, len(e.Validadores)),
		Contas:            make(map[string]*Conta, len(e.Contas)),
		Itinerarios:       make(map[string]*ItinerarioLedger, len(e.Itinerarios)),
		Reputacao:         make(map[string][]RegistroReputacao, len(e.Reputacao)),
		AvaliacoesFeitas:  make(map[string]bool, len(e.AvaliacoesFeitas)),
		OcorrenciasFeitas: make(map[string]bool, len(e.OcorrenciasFeitas)),
	}
	for k, v := range e.Validadores {
		copia.Validadores[k] = v
	}
	for k, c := range e.Contas {
		cc := *c
		copia.Contas[k] = &cc
	}
	for k, it := range e.Itinerarios {
		itCopy := *it
		itCopy.Trechos = make([]TrechoEscrow, len(it.Trechos))
		copy(itCopy.Trechos, it.Trechos)
		copia.Itinerarios[k] = &itCopy
	}
	for k, regs := range e.Reputacao {
		rCopy := make([]RegistroReputacao, len(regs))
		copy(rCopy, regs)
		copia.Reputacao[k] = rCopy
	}
	for k, v := range e.AvaliacoesFeitas {
		copia.AvaliacoesFeitas[k] = v
	}
	for k, v := range e.OcorrenciasFeitas {
		copia.OcorrenciasFeitas[k] = v
	}
	return copia
}

func (e *EstadoMundial) obterOuCriarConta(pubKey string) *Conta {
	c, existe := e.Contas[pubKey]
	if !existe {
		c = &Conta{PubKey: pubKey}
		e.Contas[pubKey] = c
	}
	return c
}

// valida assinatura, nonce e regras de negocio, mutando o estado se valido
func (e *EstadoMundial) AplicarTransacao(tx Transacao, blocoTimestamp int64) error {
	if err := tx.ValidarAssinatura(); err != nil {
		return err
	}

	contaRemetente := e.obterOuCriarConta(tx.RemetentePubKey)
	nonceEsperado := contaRemetente.Nonce + 1
	if tx.Nonce != nonceEsperado {
		return fmt.Errorf("nonce invalido para %s: esperado %d, recebido %d (possivel replay ou gasto duplo)",
			tx.RemetentePubKey, nonceEsperado, tx.Nonce)
	}

	var err error
	switch tx.Tipo {
	case TxEmitirCredito:
		err = e.aplicarEmitirCredito(tx)
	case TxReservarEscrow:
		err = e.aplicarReservarEscrow(tx, contaRemetente)
	case TxConcluirViagem:
		err = e.aplicarConcluirViagem(tx)
	case TxCancelarItinerario:
		err = e.aplicarCancelarItinerario(tx, blocoTimestamp)
	case TxAvaliar:
		err = e.aplicarAvaliar(tx, blocoTimestamp)
	case TxRegistrarOcorrencia:
		err = e.aplicarRegistrarOcorrencia(tx, blocoTimestamp)
	default:
		return fmt.Errorf("tipo de transacao desconhecido: %s", tx.Tipo)
	}

	if err != nil {
		return err
	}

	contaRemetente.Nonce = tx.Nonce
	return nil
}

func (e *EstadoMundial) aplicarEmitirCredito(tx Transacao) error {
	if !e.Validadores[tx.RemetentePubKey] {
		return errors.New("apenas validadores autorizados do consorcio podem emitir creditos")
	}
	var p PayloadEmitirCredito
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload EMITIRCREDITO invalido")
	}
	if p.DestinoPubKey == "" || p.ValorCentavos <= 0 {
		return errors.New("destino ou valor invalido na emissao de credito")
	}
	dest := e.obterOuCriarConta(p.DestinoPubKey)
	dest.SaldoDisponivel += p.ValorCentavos
	return nil
}

func (e *EstadoMundial) aplicarReservarEscrow(tx Transacao, passageiro *Conta) error {
	var p PayloadReservarEscrow
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload RESERVARESCROW invalido")
	}
	if p.ItinerarioID == "" || len(p.Trechos) == 0 {
		return errors.New("itinerario deve conter identificador e ao menos um trecho")
	}
	if _, existe := e.Itinerarios[p.ItinerarioID]; existe {
		return fmt.Errorf("itinerario %s ja registrado no ledger", p.ItinerarioID)
	}

	var valorTotal int64
	for _, tr := range p.Trechos {
		if tr.MotoristaPubKey == "" || tr.ValorCentavos <= 0 {
			return errors.New("trecho com motorista ou valor invalido")
		}
		if tr.MotoristaPubKey == tx.RemetentePubKey {
			return errors.New("passageiro nao pode reservar carona ofertada por si mesmo")
		}
		valorTotal += tr.ValorCentavos
	}

	if passageiro.SaldoDisponivel < valorTotal {
		return fmt.Errorf("saldo insuficiente: disponivel %d, necessario %d", passageiro.SaldoDisponivel, valorTotal)
	}

	// compromete os creditos em escrow ate a conclusao ou cancelamento da viagem.
	passageiro.SaldoDisponivel -= valorTotal
	passageiro.SaldoBloqueado += valorTotal

	trechosCopia := make([]TrechoEscrow, len(p.Trechos))
	copy(trechosCopia, p.Trechos)

	e.Itinerarios[p.ItinerarioID] = &ItinerarioLedger{
		ItinerarioID:     p.ItinerarioID,
		PassageiroID:     p.PassageiroID,
		PassageiroPubKey: tx.RemetentePubKey,
		DataPartida:      p.DataPartida,
		Trechos:          trechosCopia,
		ValorTotal:       valorTotal,
		Status:           StatusConfirmado,
		TxConfirmacaoID:  tx.ID,
	}
	return nil
}

func (e *EstadoMundial) aplicarConcluirViagem(tx Transacao) error {
	var p PayloadConcluirViagem
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload CONCLUIRVIAGEM invalido")
	}
	itin, existe := e.Itinerarios[p.ItinerarioID]
	if !existe {
		return fmt.Errorf("itinerario %s inexistente", p.ItinerarioID)
	}
	if itin.Status != StatusConfirmado {
		return fmt.Errorf("itinerario %s nao esta em estado CONFIRMADO (atual: %s)", p.ItinerarioID, itin.Status)
	}

	if !ehParticipanteItinerario(itin, tx.RemetentePubKey) {
		return errors.New("apenas o passageiro ou um motorista participante pode concluir a viagem")
	}

	passageiro := e.obterOuCriarConta(itin.PassageiroPubKey)
	if passageiro.SaldoBloqueado < itin.ValorTotal {
		return errors.New("inconsistencia interna: saldo bloqueado menor que o valor do itinerario")
	}

	//debita escrow e remunera todos os motoristas de todos os trechos
	passageiro.SaldoBloqueado -= itin.ValorTotal
	for _, tr := range itin.Trechos {
		mot := e.obterOuCriarConta(tr.MotoristaPubKey)
		mot.SaldoDisponivel += tr.ValorCentavos
	}

	itin.Status = StatusConcluido
	itin.ValorRepassado = itin.ValorTotal
	itin.TxEncerramentoID = tx.ID
	return nil
}

func (e *EstadoMundial) aplicarCancelarItinerario(tx Transacao, blocoTimestamp int64) error {
	var p PayloadCancelarItinerario
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload CANCELARITINERARIO invalido")
	}
	itin, existe := e.Itinerarios[p.ItinerarioID]
	if !existe {
		return fmt.Errorf("itinerario %s inexistente", p.ItinerarioID)
	}
	if itin.Status != StatusConfirmado {
		return fmt.Errorf("itinerario %s nao pode ser cancelado no estado %s", p.ItinerarioID, itin.Status)
	}

	ehPassageiro := tx.RemetentePubKey == itin.PassageiroPubKey
	ehMotorista := ehMotoristaDoItinerario(itin, tx.RemetentePubKey)
	if !ehPassageiro && !ehMotorista {
		return errors.New("apenas participantes do itinerario podem solicitar cancelamento")
	}

	passageiro := e.obterOuCriarConta(itin.PassageiroPubKey)
	passageiro.SaldoBloqueado -= itin.ValorTotal

	if ehMotorista {
		// Cancelamento pelo motorista: estorno integral ao passageiro e registro de penalidade
		passageiro.SaldoDisponivel += itin.ValorTotal
		itin.ValorEstornado = itin.ValorTotal
		itin.ValorRepassado = 0
		e.Reputacao[tx.RemetentePubKey] = append(e.Reputacao[tx.RemetentePubKey], RegistroReputacao{
			ID:           tx.ID,
			ItinerarioID: itin.ItinerarioID,
			AlvoPubKey:   tx.RemetentePubKey,
			AutorPubKey:  tx.RemetentePubKey,
			Tipo:         RepCancelamentoMotorista,
			Descricao:    p.Motivo,
			Timestamp:    blocoTimestamp,
		})
	} else {
		// Cancelamento pelo passageiro: regra deterministica da rede baseada no timestamp do bloco
		antecedencia := itin.DataPartida - blocoTimestamp
		if antecedencia > JanelaCancelamentoGratuitoSeg {
			passageiro.SaldoDisponivel += itin.ValorTotal
			itin.ValorEstornado = itin.ValorTotal
			itin.ValorRepassado = 0
		} else {
			// Cancelamento tardio: retem 30% por trecho para os motoristas e estorna o restante
			var totalRetido int64
			for _, tr := range itin.Trechos {
				multaTrecho := (tr.ValorCentavos * PercentualMultaCancelamentoTardio) / 100
				mot := e.obterOuCriarConta(tr.MotoristaPubKey)
				mot.SaldoDisponivel += multaTrecho
				totalRetido += multaTrecho
			}
			estorno := itin.ValorTotal - totalRetido
			passageiro.SaldoDisponivel += estorno
			itin.ValorEstornado = estorno
			itin.ValorRepassado = totalRetido

			e.Reputacao[tx.RemetentePubKey] = append(e.Reputacao[tx.RemetentePubKey], RegistroReputacao{
				ID:           tx.ID,
				ItinerarioID: itin.ItinerarioID,
				AlvoPubKey:   tx.RemetentePubKey,
				AutorPubKey:  tx.RemetentePubKey,
				Tipo:         RepCancelamentoTardio,
				Descricao:    fmt.Sprintf("cancelamento tardio (%s)", p.Motivo),
				Timestamp:    blocoTimestamp,
			})
		}
	}

	itin.Status = StatusCancelado
	itin.CanceladoPor = tx.RemetentePubKey
	itin.TxEncerramentoID = tx.ID
	return nil
}

func (e *EstadoMundial) aplicarAvaliar(tx Transacao, blocoTimestamp int64) error {
	var p PayloadAvaliar
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload AVALIAR invalido")
	}
	if p.Nota < 1 || p.Nota > 5 {
		return errors.New("nota de avaliacao deve estar entre 1 e 5")
	}
	itin, existe := e.Itinerarios[p.ItinerarioID]
	if !existe {
		return fmt.Errorf("itinerario %s inexistente", p.ItinerarioID)
	}
	if itin.Status != StatusConcluido {
		return errors.New("avaliacoes so sao permitidas apos a conclusao da viagem")
	}
	if !relacaoValidaNoItinerario(itin, tx.RemetentePubKey, p.AlvoPubKey) {
		return errors.New("somente participantes que viajaram juntos podem se avaliar")
	}

	chave := fmt.Sprintf("%s|%s|%s", p.ItinerarioID, tx.RemetentePubKey, p.AlvoPubKey)
	if e.AvaliacoesFeitas[chave] {
		return errors.New("avaliacao duplicada para este itinerario e destinatario")
	}

	e.AvaliacoesFeitas[chave] = true
	e.Reputacao[p.AlvoPubKey] = append(e.Reputacao[p.AlvoPubKey], RegistroReputacao{
		ID:           tx.ID,
		ItinerarioID: p.ItinerarioID,
		AlvoPubKey:   p.AlvoPubKey,
		AutorPubKey:  tx.RemetentePubKey,
		Tipo:         RepAvaliacao,
		Nota:         p.Nota,
		Descricao:    p.Comentario,
		Timestamp:    blocoTimestamp,
	})
	return nil
}

func (e *EstadoMundial) aplicarRegistrarOcorrencia(tx Transacao, blocoTimestamp int64) error {
	var p PayloadRegistrarOcorrencia
	if err := json.Unmarshal(tx.Payload, &p); err != nil {
		return errors.New("payload REGISTRAROCORRENCIA invalido")
	}
	if p.Tipo != RepAusenciaEmbarque && p.Tipo != RepDenuncia {
		return errors.New("tipo de ocorrencia invalido: use AUSENCIAEMBARQUE ou DENUNCIA")
	}
	itin, existe := e.Itinerarios[p.ItinerarioID]
	if !existe {
		return fmt.Errorf("itinerario %s inexistente", p.ItinerarioID)
	}
	if !relacaoValidaNoItinerario(itin, tx.RemetentePubKey, p.AlvoPubKey) {
		return errors.New("ocorrencia rejeitada: autor e alvo nao possuem vinculo neste itinerario")
	}

	chave := fmt.Sprintf("%s|%s|%s|%s", p.ItinerarioID, p.Tipo, tx.RemetentePubKey, p.AlvoPubKey)
	if e.OcorrenciasFeitas[chave] {
		return errors.New("ocorrencia duplicada para este itinerario")
	}

	e.OcorrenciasFeitas[chave] = true
	e.Reputacao[p.AlvoPubKey] = append(e.Reputacao[p.AlvoPubKey], RegistroReputacao{
		ID:           tx.ID,
		ItinerarioID: p.ItinerarioID,
		AlvoPubKey:   p.AlvoPubKey,
		AutorPubKey:  tx.RemetentePubKey,
		Tipo:         p.Tipo,
		Descricao:    p.Descricao,
		Timestamp:    blocoTimestamp,
	})
	return nil
}

func ehMotoristaDoItinerario(itin *ItinerarioLedger, pubKey string) bool {
	for _, tr := range itin.Trechos {
		if tr.MotoristaPubKey == pubKey {
			return true
		}
	}
	return false
}

func ehParticipanteItinerario(itin *ItinerarioLedger, pubKey string) bool {
	return itin.PassageiroPubKey == pubKey || ehMotoristaDoItinerario(itin, pubKey)
}

// relacaoValidaNoItinerario garante que passageiro avalie/denuncie motorista do itinerario e vice-versa.
func relacaoValidaNoItinerario(itin *ItinerarioLedger, autor, alvo string) bool {
	if autor == alvo {
		return false
	}
	if autor == itin.PassageiroPubKey && ehMotoristaDoItinerario(itin, alvo) {
		return true
	}
	if ehMotoristaDoItinerario(itin, autor) && alvo == itin.PassageiroPubKey {
		return true
	}
	return false
}
