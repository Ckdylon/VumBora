package blockchain

import (
	"encoding/json"
	"testing"
	"vumbora/internal/cripto"
)

func criarTxAssinada(t *testing.T, tipo TipoTransacao, chaves cripto.ParChaves, nonce uint64, ts int64, payload any) Transacao {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("erro ao serializar payload: %v", err)
	}
	tx := Transacao{
		Tipo:            tipo,
		RemetentePubKey: chaves.PubKeyHex,
		Nonce:           nonce,
		Timestamp:       ts,
		Payload:         raw,
	}
	if err := tx.Assinar(chaves.PrivKeyHex); err != nil {
		t.Fatalf("erro ao assinar tx: %v", err)
	}
	return tx
}

func TestFluxoEscrowSplitAtomicoEReputacao(t *testing.T) {
	valA := cripto.GerarParChavesDeterministico("VAL_EMP_A")
	pass := cripto.GerarParChavesDeterministico("PASS_JOAO")
	motA := cripto.GerarParChavesDeterministico("MOT_EMP_A")
	motB := cripto.GerarParChavesDeterministico("MOT_EMP_B")
	intruso := cripto.GerarParChavesDeterministico("INTRUSO")

	estado := NovoEstadoMundial([]string{valA.PubKeyHex})
	agora := int64(1700000000)

	// 1. Emissao de credito pelo validador (R$ 100,00 = 10000 centavos)
	txCred := criarTxAssinada(t, TxEmitirCredito, valA, 1, agora, PayloadEmitirCredito{
		DestinoPubKey: pass.PubKeyHex,
		ValorCentavos: 10000,
		Motivo:        "recarga inicial",
	})
	if err := estado.AplicarTransacao(txCred, agora); err != nil {
		t.Fatalf("falha ao emitir credito: %v", err)
	}

	// 2. Reserva multi-trecho com escrow (EMP_A: 3000 + EMP_B: 4500 = 7500)
	txRes := criarTxAssinada(t, TxReservarEscrow, pass, 1, agora, PayloadReservarEscrow{
		ItinerarioID: "ITIN-001",
		DataPartida:  agora + 48*3600,
		Trechos: []TrechoEscrow{
			{EmpresaID: "EMP_A", CaronaID: "EMP_A-C1", MotoristaPubKey: motA.PubKeyHex, Origem: "Salvador", Destino: "Feira", ValorCentavos: 3000},
			{EmpresaID: "EMP_B", CaronaID: "EMP_B-C2", MotoristaPubKey: motB.PubKeyHex, Origem: "Feira", Destino: "Serrinha", ValorCentavos: 4500},
		},
	})
	if err := estado.AplicarTransacao(txRes, agora); err != nil {
		t.Fatalf("falha ao reservar escrow: %v", err)
	}

	if estado.Contas[pass.PubKeyHex].SaldoDisponivel != 2500 || estado.Contas[pass.PubKeyHex].SaldoBloqueado != 7500 {
		t.Fatalf("saldo incorreto apos escrow: %+v", estado.Contas[pass.PubKeyHex])
	}

	// 3. Tentativa de gasto duplo / replay da mesma transacao deve falhar pelo Nonce
	if err := estado.AplicarTransacao(txRes, agora); err == nil {
		t.Fatal("esperava rejeicao de replay/gasto duplo")
	}

	// 4. Conclusao atomica da viagem libera os creditos simultaneamente para motA e motB
	txConc := criarTxAssinada(t, TxConcluirViagem, pass, 2, agora+5000, PayloadConcluirViagem{
		ItinerarioID: "ITIN-001",
	})
	if err := estado.AplicarTransacao(txConc, agora+5000); err != nil {
		t.Fatalf("falha ao concluir viagem: %v", err)
	}

	if estado.Contas[pass.PubKeyHex].SaldoBloqueado != 0 {
		t.Fatalf("escrow deveria estar zerado, atual: %d", estado.Contas[pass.PubKeyHex].SaldoBloqueado)
	}
	if estado.Contas[motA.PubKeyHex].SaldoDisponivel != 3000 || estado.Contas[motB.PubKeyHex].SaldoDisponivel != 4500 {
		t.Fatalf("split atomico incorreto: motA=%d motB=%d",
			estado.Contas[motA.PubKeyHex].SaldoDisponivel, estado.Contas[motB.PubKeyHex].SaldoDisponivel)
	}

	// 5. Intruso nao pode avaliar viagem em que nao participou
	txAvalFalsa := criarTxAssinada(t, TxAvaliar, intruso, 1, agora+6000, PayloadAvaliar{
		ItinerarioID: "ITIN-001",
		AlvoPubKey:   motA.PubKeyHex,
		Nota:         1,
		Comentario:   "avaliacao falsa",
	})
	if err := estado.AplicarTransacao(txAvalFalsa, agora+6000); err == nil {
		t.Fatal("esperava rejeicao de avaliacao feita por quem nao viajou")
	}

	// 6. Passageiro avalia motA legitimamente e tentativa duplicada e bloqueada
	txAval := criarTxAssinada(t, TxAvaliar, pass, 3, agora+6000, PayloadAvaliar{
		ItinerarioID: "ITIN-001",
		AlvoPubKey:   motA.PubKeyHex,
		Nota:         5,
		Comentario:   "pontual",
	})
	if err := estado.AplicarTransacao(txAval, agora+6000); err != nil {
		t.Fatalf("falha na avaliacao legitima: %v", err)
	}
	txAvalDup := criarTxAssinada(t, TxAvaliar, pass, 4, agora+6100, PayloadAvaliar{
		ItinerarioID: "ITIN-001",
		AlvoPubKey:   motA.PubKeyHex,
		Nota:         5,
		Comentario:   "duplicada",
	})
	if err := estado.AplicarTransacao(txAvalDup, agora+6100); err == nil {
		t.Fatal("esperava bloqueio de avaliacao duplicada")
	}
}

func TestCancelamentoTardioRegraDaRede(t *testing.T) {
	valA := cripto.GerarParChavesDeterministico("VAL_EMP_A")
	pass := cripto.GerarParChavesDeterministico("PASS_MARIA")
	motA := cripto.GerarParChavesDeterministico("MOT_CARLOS")

	estado := NovoEstadoMundial([]string{valA.PubKeyHex})
	agora := int64(1700000000)
	partida := agora + 10*3600 // faltam apenas 10h (< 24h => cancelamento tardio)

	_ = estado.AplicarTransacao(criarTxAssinada(t, TxEmitirCredito, valA, 1, agora, PayloadEmitirCredito{
		DestinoPubKey: pass.PubKeyHex,
		ValorCentavos: 5000,
	}), agora)

	_ = estado.AplicarTransacao(criarTxAssinada(t, TxReservarEscrow, pass, 1, agora, PayloadReservarEscrow{
		ItinerarioID: "ITIN-TARDIO",
		DataPartida:  partida,
		Trechos: []TrechoEscrow{
			{EmpresaID: "EMP_A", CaronaID: "EMP_A-C1", MotoristaPubKey: motA.PubKeyHex, Origem: "A", Destino: "B", ValorCentavos: 5000},
		},
	}), agora)

	txCanc := criarTxAssinada(t, TxCancelarItinerario, pass, 2, agora+100, PayloadCancelarItinerario{
		ItinerarioID: "ITIN-TARDIO",
		Motivo:       "imprevisto",
	})
	if err := estado.AplicarTransacao(txCanc, agora+100); err != nil {
		t.Fatalf("falha no cancelamento tardio: %v", err)
	}

	// 30% retido (1500) para motorista, 70% estornado (3500) para passageiro
	if estado.Contas[motA.PubKeyHex].SaldoDisponivel != 1500 {
		t.Fatalf("esperava 1500 de multa para motorista, obtido %d", estado.Contas[motA.PubKeyHex].SaldoDisponivel)
	}
	if estado.Contas[pass.PubKeyHex].SaldoDisponivel != 3500 {
		t.Fatalf("esperava 3500 de estorno para passageiro, obtido %d", estado.Contas[pass.PubKeyHex].SaldoDisponivel)
	}
	if len(estado.Reputacao[pass.PubKeyHex]) != 1 || estado.Reputacao[pass.PubKeyHex][0].Tipo != RepCancelamentoTardio {
		t.Fatalf("esperava registro de CANCELAMENTOTARDIO na reputacao do passageiro")
	}
}

func TestAssinaturaForjadaRejeitada(t *testing.T) {
	valA := cripto.GerarParChavesDeterministico("VAL_EMP_A")
	vitima := cripto.GerarParChavesDeterministico("VITIMA")
	atacante := cripto.GerarParChavesDeterministico("ATACANTE")

	estado := NovoEstadoMundial([]string{valA.PubKeyHex})
	agora := int64(1700000000)

	// Atacante tenta forjar transacao colocando PubKey da vitima, mas assinando com sua propria chave
	raw, _ := json.Marshal(PayloadReservarEscrow{ItinerarioID: "ITIN-FAKE"})
	txFake := Transacao{
		Tipo:            TxReservarEscrow,
		RemetentePubKey: vitima.PubKeyHex,
		Nonce:           1,
		Timestamp:       agora,
		Payload:         raw,
	}
	_ = txFake.Assinar(atacante.PrivKeyHex)

	if err := estado.AplicarTransacao(txFake, agora); err == nil {
		t.Fatal("esperava rejeicao de transacao com assinatura forjada")
	}
}
