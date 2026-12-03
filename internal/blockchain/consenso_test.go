package blockchain

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
	"vumbora/internal/cripto"
)

type noTeste struct {
	id     string
	chaves cripto.ParChaves
	cadeia *Cadeia
	no     *NoBlockchain
	srv    *httptest.Server
	arq    string
}

func subirCluster3Nos(t *testing.T) ([]*noTeste, []string) {
	t.Helper()
	dir := t.TempDir()

	ids := []string{"EMP_A", "EMP_B", "EMP_C"}
	chaves := make([]cripto.ParChaves, 3)
	vals := make([]string, 3)
	for i, id := range ids {
		chaves[i] = cripto.GerarParChavesDeterministico("VAL_" + id)
		vals[i] = chaves[i].PubKeyHex
	}

	nos := make([]*noTeste, 3)
	muxes := make([]*http.ServeMux, 3)
	for i, id := range ids {
		arq := filepath.Join(dir, id+".json")
		cad, err := NovaCadeia(ConfigCadeia{
			EmpresaID:     id,
			ChavesNo:      chaves[i],
			Validadores:   vals,
			ArquivoCadeia: arq,
		})
		if err != nil {
			t.Fatalf("erro ao criar cadeia %s: %v", id, err)
		}
		mux := http.NewServeMux()
		srv := httptest.NewServer(mux)
		nos[i] = &noTeste{id: id, chaves: chaves[i], cadeia: cad, srv: srv, arq: arq}
		muxes[i] = mux
	}

	for i := range nos {
		peers := make(map[string]string)
		for j := range nos {
			if i != j {
				peers[nos[j].id] = nos[j].srv.URL
			}
		}
		nos[i].no = NovoNoBlockchain(nos[i].id, nos[i].cadeia, peers)
		nos[i].no.RegistrarRotasHTTP(muxes[i])
	}

	t.Cleanup(func() {
		for _, n := range nos {
			n.srv.Close()
		}
	})
	return nos, vals
}

func TestConsensoQuedaERecuperacao(t *testing.T) {
	nos, _ := subirCluster3Nos(t)
	pass := cripto.GerarParChavesDeterministico("PASSTESTE")

	// 1. EMP_A emite credito e sela Bloco 1 com quorum (3/3 ativos)
	tx1 := criarTxAssinada(t, TxEmitirCredito, nos[0].chaves, 1, time.Now().Unix(), PayloadEmitirCredito{
		DestinoPubKey: pass.PubKeyHex,
		ValorCentavos: 8000,
		Motivo:        "recarga 1",
	})
	if _, err := nos[0].no.SubmeterTransacao(tx1); err != nil {
		t.Fatalf("falha ao selar bloco 1: %v", err)
	}

	for _, n := range nos {
		if saldo := n.cadeia.ConsultarConta(pass.PubKeyHex).SaldoDisponivel; saldo != 8000 {
			t.Fatalf("no %s nao replicou saldo esperado: %d", n.id, saldo)
		}
	}

	// 2. Simula queda do no EMP_C (fecha servidor HTTP)
	nos[2].srv.Close()

	// 3. Rede continua operando com EMP_A e EMP_B (quorum 2/3)
	tx2 := criarTxAssinada(t, TxEmitirCredito, nos[1].chaves, 1, time.Now().Unix(), PayloadEmitirCredito{
		DestinoPubKey: pass.PubKeyHex,
		ValorCentavos: 2000,
		Motivo:        "recarga com EMP_C fora",
	})
	if _, err := nos[1].no.SubmeterTransacao(tx2); err != nil {
		t.Fatalf("rede deveria operar com 1 no caido (quorum 2/3): %v", err)
	}

	if saldoA := nos[0].cadeia.ConsultarConta(pass.PubKeyHex).SaldoDisponivel; saldoA != 10000 {
		t.Fatalf("EMP_A esperava 10000, obteve %d", saldoA)
	}
	if saldoB := nos[1].cadeia.ConsultarConta(pass.PubKeyHex).SaldoDisponivel; saldoB != 10000 {
		t.Fatalf("EMP_B esperava 10000, obteve %d", saldoB)
	}

	// 4. EMP_C volta e sincroniza automaticamente a cadeia valida.
	if !nos[2].no.SincronizarComPeers() {
		t.Fatal("EMP_C deveria ter sincronizado o bloco perdido")
	}
	if saldoC := nos[2].cadeia.ConsultarConta(pass.PubKeyHex).SaldoDisponivel; saldoC != 10000 {
		t.Fatalf("EMP_C apos sync esperava 10000, obteve %d", saldoC)
	}
}

func TestRejeicaoAutomaticaDeHistoricoAdulterado(t *testing.T) {
	nos, vals := subirCluster3Nos(t)
	pass := cripto.GerarParChavesDeterministico("PASS_FRAUDE")

	// Sela Bloco 1 legítimo
	tx1 := criarTxAssinada(t, TxEmitirCredito, nos[0].chaves, 1, time.Now().Unix(), PayloadEmitirCredito{
		DestinoPubKey: pass.PubKeyHex,
		ValorCentavos: 5000,
		Motivo:        "recarga legitima",
	})
	if _, err := nos[0].no.SubmeterTransacao(tx1); err != nil {
		t.Fatalf("falha ao selar bloco 1: %v", err)
	}

	// EMP_C adultera o Bloco 1 local (inclusive recalculando o hash com a propria chave)
	if err := nos[2].cadeia.AdulterarHistoricoLocal(1, true); err != nil {
		t.Fatalf("falha ao simular adulteracao local: %v", err)
	}

	// Qualquer verificacao da cadeia de EMP_C falha imediatamente por quebra de assinatura do quorum/TX
	cadeiaAdulterada := nos[2].cadeia.ObterCadeia()
	if _, err := ValidarCadeiaCompleta(cadeiaAdulterada, vals, 2); err == nil {
		t.Fatal("esperava rejeicao da cadeia adulterada de EMP_C")
	}

	// Se um novo no ou auditor tentar adotar a cadeia adulterada, ela e rejeitada automaticamente
	cadAuditor, err := NovaCadeia(ConfigCadeia{
		EmpresaID:   "AUDITOR",
		ChavesNo:    cripto.GerarParChavesDeterministico("AUDITOR"),
		Validadores: vals,
	})
	if err != nil {
		t.Fatalf("erro ao criar auditor: %v", err)
	}
	if sub, err := cadAuditor.TentarSubstituirCadeia(cadeiaAdulterada); err == nil || sub {
		t.Fatal("auditor deveria rejeitar a cadeia adulterada automaticamente")
	}

	// Ja a cadeia legitima de EMP_A e aceita normalmente
	if sub, err := cadAuditor.TentarSubstituirCadeia(nos[0].cadeia.ObterCadeia()); err != nil || !sub {
		t.Fatalf("auditor deveria aceitar a cadeia legitima de EMP_A: sub=%v err=%v", sub, err)
	}
}
