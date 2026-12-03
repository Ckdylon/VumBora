package tcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
	"vumbora/internal/blockchain"
	"vumbora/internal/cripto"
	"vumbora/internal/dominio"
	"vumbora/internal/roteamento"
)

type empresaCompleta struct {
	id      string
	chaves  cripto.ParChaves
	ger     *roteamento.GerenciadorCaronas
	cadeia  *blockchain.Cadeia
	noBC    *blockchain.NoBlockchain
	srv     *Server
	httpSrv *httptest.Server
}

func subirConsorcioCompleto(t *testing.T) ([]*empresaCompleta, []string) {
	t.Helper()
	dir := t.TempDir()
	ids := []string{"EMP_A", "EMP_B", "EMP_C"}

	chaves := make([]cripto.ParChaves, 3)
	validadores := make([]string, 3)
	for i, id := range ids {
		chaves[i] = cripto.GerarParChavesDeterministico("VAL_" + id)
		validadores[i] = chaves[i].PubKeyHex
	}

	// Cria servidores HTTP primeiro para conhecer as URLs dos peers.
	handlers := make([]http.Handler, 3)
	httpSrvs := make([]*httptest.Server, 3)
	for i := range ids {
		idx := i
		httpSrvs[idx] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handlers[idx].ServeHTTP(w, r)
		}))
	}

	empresas := make([]*empresaCompleta, 3)
	for i, id := range ids {
		peers := make(map[string]string)
		for j, outroID := range ids {
			if i != j {
				peers[outroID] = httpSrvs[j].URL
			}
		}

		arqCaronas := filepath.Join(dir, "caronas_"+id+".json")
		arqChain := filepath.Join(dir, "chain_"+id+".json")

		ger := roteamento.NovoGerenciadorConsorcio(id, arqCaronas, peers)
		cad, err := blockchain.NovaCadeia(blockchain.ConfigCadeia{
			EmpresaID:     id,
			ChavesNo:      chaves[i],
			Validadores:   validadores,
			ArquivoCadeia: arqChain,
		})
		if err != nil {
			t.Fatalf("erro ao criar cadeia %s: %v", id, err)
		}
		noBC := blockchain.NovoNoBlockchain(id, cad, peers)

		srv := NovoServidor(":0", ger)
		srv.VincularBlockchain(noBC)
		handlers[i] = srv.NovoMuxREST()

		empresas[i] = &empresaCompleta{
			id:      id,
			chaves:  chaves[i],
			ger:     ger,
			cadeia:  cad,
			noBC:    noBC,
			srv:     srv,
			httpSrv: httpSrvs[i],
		}
	}

	t.Cleanup(func() {
		for _, e := range empresas {
			e.httpSrv.Close()
		}
	})
	return empresas, validadores
}

func assinarTxTeste(t *testing.T, chaves cripto.ParChaves, nonce uint64, tipo blockchain.TipoTransacao, payload any) blockchain.Transacao {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("erro ao serializar payload: %v", err)
	}
	tx := blockchain.Transacao{
		Tipo:            tipo,
		RemetentePubKey: chaves.PubKeyHex,
		Nonce:           nonce,
		Timestamp:       time.Now().Unix(),
		Payload:         raw,
	}
	if err := tx.Assinar(chaves.PrivKeyHex); err != nil {
		t.Fatalf("erro ao assinar tx: %v", err)
	}
	return tx
}

func TestFluxoIntegrado2PCEscrowSplitQuedaEAdulteracao(t *testing.T) {
	empresas, validadores := subirConsorcioCompleto(t)
	empA, empB, empC := empresas[0], empresas[1], empresas[2]

	motA := cripto.GerarParChavesDeterministico("MOT_A")
	motB := cripto.GerarParChavesDeterministico("MOT_B")
	pass := cripto.GerarParChavesDeterministico("PASS_CAIKE")
	intruso := cripto.GerarParChavesDeterministico("INTRUSO")

	dataViagem := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// 1. Motoristas de empresas distintas publicam trechos complementares (1 assento cada).
	empA.ger.PublicarCarona(dominio.Carona{
		MotoristaID:         "motA@empA.com",
		MotoristaPubKey:     motA.PubKeyHex,
		DataPartida:         dataViagem,
		AssentosDisponiveis: 1,
		ValorPorTrecho:      30.00,
		Trechos:             []dominio.TrechoCarona{{CidadeOrigem: "Salvador", CidadeDestino: "Feira"}},
	})
	empB.ger.PublicarCarona(dominio.Carona{
		MotoristaID:         "motB@empB.com",
		MotoristaPubKey:     motB.PubKeyHex,
		DataPartida:         dataViagem,
		AssentosDisponiveis: 1,
		ValorPorTrecho:      45.00,
		Trechos:             []dominio.TrechoCarona{{CidadeOrigem: "Feira", CidadeDestino: "Serrinha"}},
	})

	// 2. EMP_A emite R$ 100,00 (10000 centavos) em tokens para o passageiro
	if _, err := empA.noBC.EmitirCreditoComoValidador(pass.PubKeyHex, 10000, "recarga"); err != nil {
		t.Fatalf("falha ao emitir credito: %v", err)
	}

	// 3. Passageiro busca itinerario multi-empresa via EMP_A
	itins := empA.ger.BuscarItinerarios("Salvador", "Serrinha", dataViagem)
	if len(itins) != 1 || len(itins[0].Trechos) != 2 {
		t.Fatalf("esperava 1 itinerario com 2 trechos, obtido: %+v", itins)
	}

	// 4. Passageiro assina RESERVARESCROW (3000 + 4500 = 7500) e executa 2PC + Escrow
	itinID := "ITIN-E2E-001"
	txEscrow := assinarTxTeste(t, pass, 1, blockchain.TxReservarEscrow, blockchain.PayloadReservarEscrow{
		ItinerarioID: itinID,
		DataPartida:  dataViagem.Unix(),
		Trechos: []blockchain.TrechoEscrow{
			{EmpresaID: "EMP_A", CaronaID: itins[0].Trechos[0].CaronaID, MotoristaPubKey: motA.PubKeyHex, Origem: "Salvador", Destino: "Feira", ValorCentavos: 3000},
			{EmpresaID: "EMP_B", CaronaID: itins[0].Trechos[1].CaronaID, MotoristaPubKey: motB.PubKeyHex, Origem: "Feira", Destino: "Serrinha", ValorCentavos: 4500},
		},
	})
	ok, msg := empA.ger.ReservarComEscrow(itins[0].ItinerarioID, "Salvador", "Serrinha", "pass@empA.com", &txEscrow)
	if !ok {
		t.Fatalf("esperava sucesso na reserva com escrow, erro: %s", msg)
	}

	// Verifica replicacao do escrow nas 3 empresas.
	for _, e := range empresas {
		c := e.cadeia.ConsultarConta(pass.PubKeyHex)
		if c.SaldoDisponivel != 2500 || c.SaldoBloqueado != 7500 {
			t.Fatalf("%s saldo divergente apos escrow: %+v", e.id, c)
		}
	}

	// 5. Simula queda de EMP_C, rede deve continuar operando com quorum 2/3 (EMP_A e EMP_B)
	empC.httpSrv.Close()

	txConcluir := assinarTxTeste(t, pass, 2, blockchain.TxConcluirViagem, blockchain.PayloadConcluirViagem{
		ItinerarioID: itinID,
	})
	if _, err := empA.noBC.SubmeterTransacao(txConcluir); err != nil {
		t.Fatalf("conclusao deveria funcionar com EMP_C offline (quorum 2/3): %v", err)
	}

	// Verifica split atomico para motA (3000) e motB (4500) em EMP_A e EMP_B
	for _, e := range []*empresaCompleta{empA, empB} {
		if e.cadeia.ConsultarConta(motA.PubKeyHex).SaldoDisponivel != 3000 {
			t.Fatalf("%s: motA esperava 3000", e.id)
		}
		if e.cadeia.ConsultarConta(motB.PubKeyHex).SaldoDisponivel != 4500 {
			t.Fatalf("%s: motB esperava 4500", e.id)
		}
		if e.cadeia.ConsultarConta(pass.PubKeyHex).SaldoBloqueado != 0 {
			t.Fatalf("%s: escrow do passageiro deveria estar zerado", e.id)
		}
	}

	// 6 Avaliacao: passageiro legitimo grava reputacao visivel em qualquer empresa
	txAvalFalsa := assinarTxTeste(t, intruso, 1, blockchain.TxAvaliar, blockchain.PayloadAvaliar{
		ItinerarioID: itinID, AlvoPubKey: motB.PubKeyHex, Nota: 1, Comentario: "falsa",
	})
	if _, err := empB.noBC.SubmeterTransacao(txAvalFalsa); err == nil {
		t.Fatal("esperava rejeicao de avaliacao por intruso")
	}

	txAvalOk := assinarTxTeste(t, pass, 3, blockchain.TxAvaliar, blockchain.PayloadAvaliar{
		ItinerarioID: itinID, AlvoPubKey: motB.PubKeyHex, Nota: 5, Comentario: "excelente",
	})
	if _, err := empA.noBC.SubmeterTransacao(txAvalOk); err != nil {
		t.Fatalf("falha na avaliacao legitima: %v", err)
	}
	if regs := empB.cadeia.ConsultarReputacao(motB.PubKeyHex); len(regs) != 1 || regs[0].Nota != 5 {
		t.Fatalf("reputacao de motB nao replicada em EMP_B: %+v", regs)
	}

	// 7. Adulteracao local em EMP_C e rejeicao automatica pela rede
	if err := empC.cadeia.AdulterarHistoricoLocal(1, true); err != nil {
		t.Fatalf("falha ao simular adulteracao em EMP_C: %v", err)
	}
	cadeiaAdulterada := empC.cadeia.ObterCadeia()
	if _, err := blockchain.ValidarCadeiaCompleta(cadeiaAdulterada, validadores, 2); err == nil {
		t.Fatal("cadeia adulterada de EMP_C deveria falhar na validacao")
	}
	if sub, _ := empA.cadeia.TentarSubstituirCadeia(cadeiaAdulterada); sub {
		t.Fatal("EMP_A jamais deve aceitar a cadeia adulterada de EMP_C")
	}

	// 8. EMP_C sincroniza com os peers honestos e descarta o historico corrompido
	if !empC.noBC.SincronizarComPeers() {
		t.Fatal("EMP_C deveria adotar a cadeia legitima mais longa de EMP_A/EMP_B")
	}
	if empC.cadeia.ConsultarConta(motB.PubKeyHex).SaldoDisponivel != 4500 {
		t.Fatalf("EMP_C nao recuperou o estado correto apos sync")
	}
}

func TestRollback2PCQuandoEscrowFalhaPorSaldoInsuficiente(t *testing.T) {
	empresas, _ := subirConsorcioCompleto(t)
	empA, empB := empresas[0], empresas[1]

	motA := cripto.GerarParChavesDeterministico("MOT_ROLLBACK_A")
	motB := cripto.GerarParChavesDeterministico("MOT_ROLLBACK_B")
	passSemSaldo := cripto.GerarParChavesDeterministico("PASS_SEM_SALDO")
	passComSaldo := cripto.GerarParChavesDeterministico("PASS_COM_SALDO")

	dataViagem := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	empA.ger.PublicarCarona(dominio.Carona{
		MotoristaID: "motA", MotoristaPubKey: motA.PubKeyHex,
		DataPartida: dataViagem, AssentosDisponiveis: 1, ValorPorTrecho: 20.00,
		Trechos: []dominio.TrechoCarona{{CidadeOrigem: "A", CidadeDestino: "B"}},
	})
	empB.ger.PublicarCarona(dominio.Carona{
		MotoristaID: "motB", MotoristaPubKey: motB.PubKeyHex,
		DataPartida: dataViagem, AssentosDisponiveis: 1, ValorPorTrecho: 20.00,
		Trechos: []dominio.TrechoCarona{{CidadeOrigem: "B", CidadeDestino: "C"}},
	})

	_, _ = empA.noBC.EmitirCreditoComoValidador(passComSaldo.PubKeyHex, 5000, "recarga")
	itins := empA.ger.BuscarItinerarios("A", "C", dataViagem)
	if len(itins) != 1 {
		t.Fatalf("esperava 1 itinerario, obtido %d", len(itins))
	}

	trechos := []blockchain.TrechoEscrow{
		{EmpresaID: "EMP_A", CaronaID: itins[0].Trechos[0].CaronaID, MotoristaPubKey: motA.PubKeyHex, Origem: "A", Destino: "B", ValorCentavos: 2000},
		{EmpresaID: "EMP_B", CaronaID: itins[0].Trechos[1].CaronaID, MotoristaPubKey: motB.PubKeyHex, Origem: "B", Destino: "C", ValorCentavos: 2000},
	}

	// Passageiro sem saldo tenta reservar: 2PC faz PREPARE, blockchain recusa, 2PC executa ABORT imediato
	txSemSaldo := assinarTxTeste(t, passSemSaldo, 1, blockchain.TxReservarEscrow, blockchain.PayloadReservarEscrow{
		ItinerarioID: "ITIN-FAIL", DataPartida: dataViagem.Unix(), Trechos: trechos,
	})
	if ok, _ := empA.ger.ReservarComEscrow(itins[0].ItinerarioID, "A", "C", "sem@saldo.com", &txSemSaldo); ok {
		t.Fatal("reserva sem saldo deveria falhar")
	}

	// Como o ABORT liberou os assentos em EMP_A e EMP_B, o passageiro com saldo consegue reservar imediatamente
	txComSaldo := assinarTxTeste(t, passComSaldo, 1, blockchain.TxReservarEscrow, blockchain.PayloadReservarEscrow{
		ItinerarioID: "ITIN-OK", DataPartida: dataViagem.Unix(), Trechos: trechos,
	})
	if ok, msg := empA.ger.ReservarComEscrow(itins[0].ItinerarioID, "A", "C", "com@saldo.com", &txComSaldo); !ok {
		t.Fatalf("esperava que os assentos estivessem livres apos rollback do escrow, erro: %s", msg)
	}
}
