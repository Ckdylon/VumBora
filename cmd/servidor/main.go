package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"vumbora/internal/blockchain"
	"vumbora/internal/cripto"
	"vumbora/internal/roteamento"
	"vumbora/internal/tcp"
)

func main() {
	empID := os.Getenv("empresaid")
	if empID == "" {
		empID = "EMP_A"
	}
	tcpAddr := os.Getenv("TCP_ADDR")
	if tcpAddr == "" {
		tcpAddr = ":8080"
	}
	httpAddr := os.Getenv("HTTP_ADDR")
	if httpAddr == "" {
		httpAddr = ":8081"
	}
	chainFile := os.Getenv("CHAIN_FILE")
	if chainFile == "" {
		chainFile = fmt.Sprintf("/data/chain_%s.json", strings.ToLower(empID))
	}

	// Lista ordenada de empresas validadoras do consorcio
	valIDsRaw := os.Getenv("VALIDADORESIDS")
	if strings.TrimSpace(valIDsRaw) == "" {
		valIDsRaw = "EMP_A,EMP_B,EMP_C"
	}
	var validadoresPub []string
	for _, id := range strings.Split(valIDsRaw, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			validadoresPub = append(validadoresPub, cripto.GerarParChavesDeterministico("VAL_"+id).PubKeyHex)
		}
	}
	chavesNo := cripto.GerarParChavesDeterministico("VAL_" + empID)

	gerenciador := roteamento.NovoGerenciador()

	cadeia, err := blockchain.NovaCadeia(blockchain.ConfigCadeia{
		EmpresaID:     empID,
		ChavesNo:      chavesNo,
		Validadores:   validadoresPub,
		ArquivoCadeia: chainFile,
	})
	if err != nil {
		log.Fatalf("erro ao inicializar blockchain: %v", err)
	}

	peers := parsePeers(os.Getenv("PEERS"))
	noBC := blockchain.NovoNoBlockchain(empID, cadeia, peers)

	srv := tcp.NovoServidor(tcpAddr, gerenciador)
	srv.VincularBlockchain(noBC)

	// Sobe API REST, Consorcio 2PC + Blockchain P2P em goroutine
	go func() {
		if err := srv.IniciarREST(httpAddr); err != nil {
			log.Fatalf("erro no servidor REST: %v", err)
		}
	}()

	// Aguarda brevemente outros containers subirem e sincroniza a cadeia
	go func() {
		time.Sleep(1500 * time.Millisecond)
		noBC.SincronizarComPeers()
	}()

	fmt.Printf("[BLOCKCHAIN] No validador %s ativo (PubKey: %s..., Quorum: %d/%d)\n",
		empID, chavesNo.PubKeyHex[:12], cadeia.Quorum(), len(validadoresPub))

	if err := srv.Iniciar(); err != nil {
		log.Fatalf("erro no servidor TCP: %v", err)
	}
}

func parsePeers(raw string) map[string]string {
	mapa := make(map[string]string)
	for _, p := range strings.Split(raw, ",") {
		kv := strings.SplitN(strings.TrimSpace(p), "=", 2)
		if len(kv) == 2 {
			url := strings.TrimRight(strings.TrimSpace(kv[1]), "/")
			if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
				url = "http://" + url
			}
			mapa[strings.TrimSpace(kv[0])] = url
		}
	}
	return mapa
}
