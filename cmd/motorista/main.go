package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
	"vumbora/internal/blockchain"
	"vumbora/internal/cripto"
	"vumbora/internal/dominio"
)

// evelopamento dos dados
// op define o indetificador remoto da solicitação
// data payload com parametros tipaods da operação
type Request struct {
	Op   string          `json:"op"`
	Data json.RawMessage `json:"data"`
}

// evelope resposta
// ok idica sucesso ou falha na transação
// msg mesagem que traz informação para verificar ou exibir na tela
// res dados que retorna da consulta
type Response struct {
	Ok  bool            `json:"ok"`
	Msg string          `json:"msg"`
	Res json.RawMessage `json:"res,omitempty"`
}

func main() {
	enderecoServidor := os.Getenv("SERVER_ADDR")
	if len(os.Args) > 1 {
		enderecoServidor = os.Args[1]
	}

	if enderecoServidor == "" {
		enderecoServidor = "localhost:8080" // se estiver vazio permite testar localmente
	}

	conn, err := net.Dial("tcp", enderecoServidor)
	fmt.Printf("Conectando ao servidor: %s \n", enderecoServidor)
	if err != nil {
		fmt.Printf("erro na conexao com o servidor %v\n", err)
		return
	}
	defer conn.Close()

	in := bufio.NewReader(os.Stdin)
	out := bufio.NewReader(conn)

	fmt.Println("------ VUMBORA - Motorista -----")
	motoristaEmail := autenticar(conn, in, out)

	carteira, arqWallet, err := cripto.CarregarOuCriarCarteira(motoristaEmail)
	if err != nil {
		fmt.Printf("Erro ao carregar carteira Ed25519: %v\n", err)
		return
	}
	fmt.Printf("Carteira Ed25519 ativa (%s)\nPubKey: %s\n", arqWallet, carteira.PubKeyHex)

	for {
		fmt.Println("\nPAINEL DO MOTORISTA (" + motoristaEmail + ")")
		fmt.Println("[1] Publicar Carona")
		fmt.Println("[2] Minhas Caronas, Passageiros e Faturamento")
		fmt.Println("[3] Cancelar Carona Inteira")
		fmt.Println("[4] Cancelar Apenas um Trecho")
		fmt.Println("[5] Consultar Saldo na Blockchain")
		fmt.Println("[6] Concluir Viagem")
		fmt.Println("[7] Cancelar Itinerário na Blockchain")
		fmt.Println("[8] Avaliar Passageiro / Registrar Ocorrência")
		fmt.Println("[9] Consultar Reputação / Auditar Itinerário")
		fmt.Println("[0] Sair")
		fmt.Print("Escolha: ")

		opt, _ := in.ReadString('\n')
		opt = strings.TrimSpace(opt)

		switch opt {
		case "1":
			publicarCarona(conn, in, out, motoristaEmail, carteira.PubKeyHex)
		case "2":
			listarCaronas(conn, out, motoristaEmail, carteira.PubKeyHex)
		case "3":
			cancelarCarona(conn, in, out, motoristaEmail)
		case "4":
			cancelarTrecho(conn, in, out, motoristaEmail)
		case "5":
			exibirSaldo(conn, out, carteira.PubKeyHex)
		case "6":
			concluirViagem(conn, in, out, carteira)
		case "7":
			cancelarItinerarioBlockchain(conn, in, out, carteira)
		case "8":
			registrarReputacao(conn, in, out, carteira)
		case "9":
			auditarMenu(conn, in, out, carteira.PubKeyHex)
		case "0":
			return

		default:
			fmt.Println("Opção inválida.")
		}
	}
}

func enviarRequisicao(conn net.Conn, out *bufio.Reader, op string, payload any) (Response, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}
	reqBytes, _ := json.Marshal(Request{Op: op, Data: data})
	if _, err := conn.Write(append(reqBytes, '\n')); err != nil {
		return Response{}, err
	}
	resStr, err := out.ReadString('\n')
	if err != nil {
		return Response{}, err
	}
	var res Response
	if err := json.Unmarshal([]byte(resStr), &res); err != nil {
		return Response{}, err
	}
	return res, nil
}

func consultarConta(conn net.Conn, out *bufio.Reader, pubKey string) (blockchain.Conta, error) {
	res, err := enviarRequisicao(conn, out, "SALDO", map[string]string{"pubkey": pubKey})
	if err != nil {
		return blockchain.Conta{}, err
	}
	if !res.Ok {
		return blockchain.Conta{}, fmt.Errorf("%s", res.Msg)
	}
	var conta blockchain.Conta
	_ = json.Unmarshal(res.Res, &conta)
	return conta, nil
}

func obterMeusItinerarios(conn net.Conn, out *bufio.Reader, pubKey string) ([]blockchain.ItinerarioLedger, error) {
	res, err := enviarRequisicao(conn, out, "MEUS_ITINERARIOS", map[string]string{"pubkey": pubKey})
	if err != nil {
		return nil, err
	}
	if !res.Ok {
		return nil, fmt.Errorf("%s", res.Msg)
	}
	var lista []blockchain.ItinerarioLedger
	_ = json.Unmarshal(res.Res, &lista)
	return lista, nil
}

func rotuloUsuario(idLegivel, pubKey string) string {
	curta := pubKey
	if len(curta) > 10 {
		curta = curta[:10] + "..."
	}
	if idLegivel != "" {
		return fmt.Sprintf("%s (%s)", idLegivel, curta)
	}
	return curta
}

func selecionarItinerario(
	conn net.Conn,
	in, out *bufio.Reader,
	pubKey string,
	filtroStatus blockchain.StatusItinerario,
	titulo string,
) (blockchain.ItinerarioLedger, bool) {
	todos, err := obterMeusItinerarios(conn, out, pubKey)
	if err != nil {
		fmt.Printf("Erro ao buscar itinerários: %v\n", err)
		return blockchain.ItinerarioLedger{}, false
	}

	var filtrados []blockchain.ItinerarioLedger
	for _, it := range todos {
		if filtroStatus == "" || it.Status == filtroStatus {
			filtrados = append(filtrados, it)
		}
	}
	if len(filtrados) == 0 {
		fmt.Println("Nenhum itinerário disponível para esta ação.")
		return blockchain.ItinerarioLedger{}, false
	}

	fmt.Printf("\n--- %s ---\n", titulo)
	for i, it := range filtrados {
		fmt.Printf("[%d] %s | Status: %s | Passageiro: %s | Total: R$ %.2f\n",
			i+1, it.ItinerarioID, it.Status,
			rotuloUsuario(it.PassageiroID, it.PassageiroPubKey),
			float64(it.ValorTotal)/100.0)
	}
	fmt.Print("Escolha o número do itinerário (ou 0 para cancelar): ")
	escStr, _ := in.ReadString('\n')
	esc, err := strconv.Atoi(strings.TrimSpace(escStr))
	if err != nil || esc < 1 || esc > len(filtrados) {
		return blockchain.ItinerarioLedger{}, false
	}
	return filtrados[esc-1], true
}

func assinarTx(conn net.Conn, out *bufio.Reader, carteira cripto.ParChaves, tipo blockchain.TipoTransacao, payload any) (blockchain.Transacao, error) {
	conta, err := consultarConta(conn, out, carteira.PubKeyHex)
	if err != nil {
		return blockchain.Transacao{}, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return blockchain.Transacao{}, err
	}
	tx := blockchain.Transacao{
		Tipo:            tipo,
		RemetentePubKey: carteira.PubKeyHex,
		Nonce:           conta.Nonce + 1,
		Timestamp:       time.Now().Unix(),
		Payload:         raw,
	}
	if err := tx.Assinar(carteira.PrivKeyHex); err != nil {
		return blockchain.Transacao{}, err
	}
	return tx, nil
}

func autenticar(conn net.Conn, in, out *bufio.Reader) string {
	for {
		fmt.Println("\n--- Autenticação ---")
		fmt.Print("Email: ")
		email, _ := in.ReadString('\n')
		email = strings.TrimSpace(email)

		fmt.Print("Senha: ")
		senha, _ := in.ReadString('\n')
		senha = strings.TrimSpace(senha)

		res, err := enviarRequisicao(conn, out, "LOGIN", map[string]string{
			"email": email,
			"senha": senha,
		})
		if err != nil {
			fmt.Println("Erro de rede ao logar.")
			continue
		}
		if res.Ok {
			fmt.Println("Acesso liberado")
			return email
		}
		fmt.Printf("%s. Tente novamente.\n", res.Msg)
	}
}

func publicarCarona(conn net.Conn, in, out *bufio.Reader, motoristaID, motoristaPubKey string) {

	fmt.Print("Data da Partida(Mes-Dia): ")
	dataEntrada, _ := in.ReadString('\n')
	data := "2026-" + strings.TrimSpace(dataEntrada)
	fmt.Print("Preço por Trecho: ")
	precoStr, _ := in.ReadString('\n')
	preco, _ := strconv.ParseFloat(strings.TrimSpace(precoStr), 64)
	fmt.Print("Assentos Disponíveis: ")
	assentosStr, _ := in.ReadString('\n')
	assentos, _ := strconv.Atoi(strings.TrimSpace(assentosStr))
	//testar cidades separadas por virgula, parece melhor de trabalhar
	fmt.Print("Rota (Cidades separadas por vírgula.): ")
	rotaStr, _ := in.ReadString('\n')

	//função para limpar e dividir as cidade por virgula
	var rota []string
	for _, c := range strings.Split(strings.TrimSpace(rotaStr), ",") {
		if cLimpa := strings.TrimSpace(c); cLimpa != "" {
			rota = append(rota, cLimpa)
		}
	}

	payload := struct {
		MotoristaID     string   `json:"motoristaid"`
		MotoristaPubKey string   `json:"motoristapubkey"`
		Data            string   `json:"data"`
		Preco           float64  `json:"preco"`
		Assentos        int      `json:"assentos"`
		Rota            []string `json:"rota"`
	}{
		MotoristaID:     strings.TrimSpace(motoristaID),
		MotoristaPubKey: motoristaPubKey,
		Data:            strings.TrimSpace(data),
		Preco:           preco,
		Assentos:        assentos,
		Rota:            rota,
	}

	res, err := enviarRequisicao(conn, out, "PUBLICAR", payload)
	if err != nil {
		fmt.Printf("erro na rede: %v\n", err)
		return
	}
	if res.Ok {
		fmt.Println(res.Msg)
	} else {
		fmt.Printf("Falha ao publicar: %s\n", res.Msg)
	}
}

func listarCaronas(conn net.Conn, out *bufio.Reader, motoristaEmail, pubKey string) {
	res, err := enviarRequisicao(conn, out, "MINHASCARONAS", map[string]string{"motoristaid": motoristaEmail})
	if err != nil {
		fmt.Println("Erro de rede.")
		return
	}
	var caronas []dominio.Carona
	_ = json.Unmarshal(res.Res, &caronas)

	if len(caronas) == 0 {
		fmt.Println("Nenhuma carona ativa encontrada.")
	} else {
		for _, c := range caronas {
			totalGanhos := 0.0
			fmt.Printf("\n========================================\n")
			fmt.Printf("Carona ID: %s | Partida: %s\n", c.Id, c.DataPartida.Format("02/01/2006"))
			fmt.Println("Trechos:")
			for _, tr := range c.Trechos {
				status := "Ativo"
				if tr.Cancelado {
					status = "CANCELADO"
				}
				ganhoTrecho := float64(tr.AssentosOcupados) * c.ValorPorTrecho
				if !tr.Cancelado {
					totalGanhos += ganhoTrecho
				}
				passStr := "nenhum"
				if len(tr.Passageiros) > 0 {
					passStr = strings.Join(tr.Passageiros, ", ")
				}
				fmt.Printf("  • [%s] %s -> %s | Ocupação: %d/%d | Ganho: R$ %.2f\n",
					status, tr.CidadeOrigem, tr.CidadeDestino, tr.AssentosOcupados, c.AssentosDisponiveis, ganhoTrecho)
				fmt.Printf("    Passageiros confirmados (IDs): %s\n", passStr)
			}
			fmt.Printf("FATURAMENTO ESTIMADO: R$ %.2f\n", totalGanhos)
			fmt.Println("========================================")
		}
	}

	itins, err := obterMeusItinerarios(conn, out, pubKey)
	if err == nil && len(itins) > 0 {
		fmt.Println("\n--- ITINERÁRIOS REGISTRADOS NA BLOCKCHAIN ---")
		for i, it := range itins {
			fmt.Printf("[%d] %s | Status: %s | Passageiro: %s | Total: R$ %.2f\n",
				i+1, it.ItinerarioID, it.Status,
				rotuloUsuario(it.PassageiroID, it.PassageiroPubKey),
				float64(it.ValorTotal)/100.0)
		}
	}
}

func cancelarCarona(conn net.Conn, in, out *bufio.Reader, motoristaEmail string) {
	fmt.Print("Digite o ID da Carona para cancelar: ")
	caronaID, _ := in.ReadString('\n')

	res, err := enviarRequisicao(conn, out, "CANCELAR", map[string]string{
		"caronaid":    strings.TrimSpace(caronaID),
		"motoristaid": motoristaEmail,
	})
	if err != nil {
		fmt.Println("Erro de rede.")
		return
	}
	fmt.Println(res.Msg)
}

func cancelarTrecho(conn net.Conn, in, out *bufio.Reader, motoristaEmail string) {
	fmt.Print("ID da Carona (ex: EMP_A-C1): ")
	id, _ := in.ReadString('\n')
	fmt.Print("Cidade Origem do Trecho: ")
	origem, _ := in.ReadString('\n')
	fmt.Print("Cidade Destino do Trecho: ")
	destino, _ := in.ReadString('\n')

	res, err := enviarRequisicao(conn, out, "CANCELARTRECHO", map[string]string{
		"caronaid":    strings.TrimSpace(id),
		"motoristaid": motoristaEmail,
		"origem":      strings.TrimSpace(origem),
		"destino":     strings.TrimSpace(destino),
	})
	if err != nil {
		fmt.Println("Erro de rede.")
		return
	}
	fmt.Println(res.Msg)
}

func exibirSaldo(conn net.Conn, out *bufio.Reader, pubKey string) {
	conta, err := consultarConta(conn, out, pubKey)
	if err != nil {
		fmt.Printf("Erro ao consultar saldo: %v\n", err)
		return
	}
	fmt.Printf("\n--- CARTEIRA BLOCKCHAIN ---\nPubKey: %s\nSaldo Disponível: R$ %.2f\nSaldo em Escrow:  R$ %.2f\nNonce atual:      %d\n",
		conta.PubKey, float64(conta.SaldoDisponivel)/100.0, float64(conta.SaldoBloqueado)/100.0, conta.Nonce)
}

func concluirViagem(conn net.Conn, in, out *bufio.Reader, carteira cripto.ParChaves) {
	itin, ok := selecionarItinerario(conn, in, out, carteira.PubKeyHex, blockchain.StatusConfirmado, "CONCLUIR VIAGEM")
	if !ok {
		return
	}

	tx, err := assinarTx(conn, out, carteira, blockchain.TxConcluirViagem, blockchain.PayloadConcluirViagem{
		ItinerarioID: itin.ItinerarioID,
	})
	if err != nil {
		fmt.Printf("Erro ao assinar transação: %v\n", err)
		return
	}
	res, err := enviarRequisicao(conn, out, "CONCLUIR_VIAGEM", tx)
	if err != nil {
		fmt.Printf("Erro de rede: %v\n", err)
		return
	}
	fmt.Println(res.Msg)
}

func cancelarItinerarioBlockchain(conn net.Conn, in, out *bufio.Reader, carteira cripto.ParChaves) {
	itin, ok := selecionarItinerario(conn, in, out, carteira.PubKeyHex, blockchain.StatusConfirmado, "CANCELAR ITINERÁRIO")
	if !ok {
		return
	}

	fmt.Print("Motivo do cancelamento: ")
	motivo, _ := in.ReadString('\n')

	tx, err := assinarTx(conn, out, carteira, blockchain.TxCancelarItinerario, blockchain.PayloadCancelarItinerario{
		ItinerarioID: itin.ItinerarioID,
		Motivo:       strings.TrimSpace(motivo),
	})
	if err != nil {
		fmt.Printf("Erro ao assinar transação: %v\n", err)
		return
	}
	res, err := enviarRequisicao(conn, out, "CANCELAR_ITINERARIO", map[string]any{
		"tx": tx,
	})
	if err != nil {
		fmt.Printf("Erro de rede: %v\n", err)
		return
	}
	fmt.Println(res.Msg)
}

func registrarReputacao(conn net.Conn, in, out *bufio.Reader, carteira cripto.ParChaves) {
	fmt.Println("[1] Avaliar Passageiro (nota 1 a 5)")
	fmt.Println("[2] Registrar Ausência no Embarque")
	fmt.Println("[3] Registrar Denúncia")
	fmt.Print("Opção: ")
	op, _ := in.ReadString('\n')
	op = strings.TrimSpace(op)
	if op != "1" && op != "2" && op != "3" {
		fmt.Println("Opção inválida.")
		return
	}

	filtro := blockchain.StatusItinerario("")
	if op == "1" {
		filtro = blockchain.StatusConcluido
	}
	itin, ok := selecionarItinerario(conn, in, out, carteira.PubKeyHex, filtro, "SELECIONE A VIAGEM DO PASSAGEIRO")
	if !ok {
		return
	}

	fmt.Printf("Passageiro selecionado: %s\n", rotuloUsuario(itin.PassageiroID, itin.PassageiroPubKey))

	if op == "1" {
		fmt.Print("Nota (1-5): ")
		notaStr, _ := in.ReadString('\n')
		nota, _ := strconv.Atoi(strings.TrimSpace(notaStr))
		fmt.Print("Comentário: ")
		com, _ := in.ReadString('\n')

		tx, err := assinarTx(conn, out, carteira, blockchain.TxAvaliar, blockchain.PayloadAvaliar{
			ItinerarioID: itin.ItinerarioID,
			AlvoPubKey:   itin.PassageiroPubKey,
			Nota:         nota,
			Comentario:   strings.TrimSpace(com),
		})
		if err != nil {
			fmt.Printf("Erro: %v\n", err)
			return
		}
		res, _ := enviarRequisicao(conn, out, "AVALIAR", tx)
		fmt.Println(res.Msg)
		return
	}

	tipoOc := blockchain.RepAusenciaEmbarque
	if op == "3" {
		tipoOc = blockchain.RepDenuncia
	}
	fmt.Print("Descrição da ocorrência: ")
	desc, _ := in.ReadString('\n')

	tx, err := assinarTx(conn, out, carteira, blockchain.TxRegistrarOcorrencia, blockchain.PayloadRegistrarOcorrencia{
		ItinerarioID: itin.ItinerarioID,
		AlvoPubKey:   itin.PassageiroPubKey,
		Tipo:         tipoOc,
		Descricao:    strings.TrimSpace(desc),
	})
	if err != nil {
		fmt.Printf("Erro: %v\n", err)
		return
	}
	res, _ := enviarRequisicao(conn, out, "OCORRENCIA", tx)
	fmt.Println(res.Msg)
}

func auditarMenu(conn net.Conn, in, out *bufio.Reader, minhaPubKey string) {
	fmt.Println("[1] Minha Reputação")
	fmt.Println("[2] Reputação de Passageiro das minhas viagens")
	fmt.Println("[3] Auditar um dos meus Itinerários")
	fmt.Print("Opção: ")
	op, _ := in.ReadString('\n')
	op = strings.TrimSpace(op)

	switch op {
	case "1":
		exibirReputacao(conn, out, minhaPubKey)
	case "2":
		itin, ok := selecionarItinerario(conn, in, out, minhaPubKey, "", "ESCOLHA A VIAGEM DO PASSAGEIRO")
		if !ok {
			return
		}
		exibirReputacao(conn, out, itin.PassageiroPubKey)
	case "3":
		itin, ok := selecionarItinerario(conn, in, out, minhaPubKey, "", "AUDITAR ITINERÁRIO")
		if !ok {
			return
		}
		res, err := enviarRequisicao(conn, out, "AUDITAR_ITINERARIO", map[string]string{"itinerario_id": itin.ItinerarioID})
		if err != nil || !res.Ok {
			fmt.Printf("Erro: %v %s\n", err, res.Msg)
			return
		}
		b, _ := json.MarshalIndent(res.Res, "", "  ")
		fmt.Println(string(b))
	}
}

func exibirReputacao(conn net.Conn, out *bufio.Reader, pubKey string) {
	res, err := enviarRequisicao(conn, out, "REPUTACAO", map[string]string{"pubkey": pubKey})
	if err != nil || !res.Ok {
		fmt.Printf("Erro: %v %s\n", err, res.Msg)
		return
	}
	var regs []blockchain.RegistroReputacao
	_ = json.Unmarshal(res.Res, &regs)
	if len(regs) == 0 {
		fmt.Println("Nenhum registro de reputação encontrado.")
		return
	}
	for _, r := range regs {
		fmt.Printf("• [%s] Itin: %s | Nota: %d | Desc: %s | Autor: %s...\n",
			r.Tipo, r.ItinerarioID, r.Nota, r.Descricao, r.AutorPubKey[:min(12, len(r.AutorPubKey))])
	}
}
