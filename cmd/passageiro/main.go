package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
	"vumbora/internal/blockchain"
	"vumbora/internal/cripto"
	"vumbora/internal/roteamento"
)

// replicando as structs do protocolo cliente. As tags ajuda
type MensagemRequisicao struct {
	Op   string          `json:"op"`
	Data json.RawMessage `json:"data"`
}
type MensagemResposta struct {
	Ok  bool            `json:"ok"`
	Msg string          `json:"msg"`
	Res json.RawMessage `json:"res,omitempty"`
}
type PayloadBusca struct {
	Origem  string `json:"origem"`
	Destino string `json:"destino"`
	// depois colocaro time aqui, testar primeiro a outra logica
}

func main() {

	enderecoServidor := os.Getenv("SERVER_ADDR")
	if len(os.Args) > 1 {
		enderecoServidor = os.Args[1]
	}

	if enderecoServidor == "" {
		enderecoServidor = "localhost:8080" // se estiver vazio permite testar localmente
	}

	conexaoTCP, err := net.Dial("tcp", enderecoServidor)
	fmt.Printf("Conectando ao servidor: %s \n", enderecoServidor)
	if err != nil {
		fmt.Printf("erro na conexao com o servidor %v\n", err)
		return
	}
	defer conexaoTCP.Close()

	fmt.Println("------ VUMBORA - Passageiro -----")

	//usando buffer para entradas do teclado
	leitorTerminal := bufio.NewReader(os.Stdin)
	leitorRede := bufio.NewReader(conexaoTCP)
	emailPassageiro := autenticar(conexaoTCP, leitorTerminal, leitorRede)

	carteira, arqWallet, err := cripto.CarregarOuCriarCarteira(emailPassageiro)
	if err != nil {
		fmt.Printf("Erro ao carregar carteira Ed25519: %v\n", err)
		return
	}
	fmt.Printf("Carteira Ed25519 ativa (%s)\nPubKey: %s\n", arqWallet, carteira.PubKeyHex)

	for {
		fmt.Println("\nMENU PASSAGEIRO (" + emailPassageiro + ")")
		fmt.Println("[1] Buscar e Reservar Carona")
		fmt.Println("[2] Minhas Viagens Confirmadas")
		fmt.Println("[3] Carteira: Saldo e Recarga de Créditos")
		fmt.Println("[4] Concluir Viagem")
		fmt.Println("[5] Cancelar Itinerário na Blockchain")
		fmt.Println("[6] Avaliar Motorista / Registrar Ocorrência")
		fmt.Println("[7] Auditoria (Itinerário, Reputação ou Cadeia)")
		fmt.Println("[0] Sair")
		fmt.Print("Escolha uma opção: ")

		opcaoMenu, _ := leitorTerminal.ReadString('\n')
		opcaoMenu = strings.TrimSpace(opcaoMenu)

		switch opcaoMenu {
		case "1":
			buscarEReservar(conexaoTCP, leitorTerminal, leitorRede, emailPassageiro, carteira)
		case "2":
			listarMinhasViagens(conexaoTCP, leitorRede, emailPassageiro, carteira.PubKeyHex)
		case "3":
			menuCarteira(conexaoTCP, leitorTerminal, leitorRede, carteira.PubKeyHex)
		case "4":
			concluirViagem(conexaoTCP, leitorTerminal, leitorRede, carteira)
		case "5":
			cancelarItinerario(conexaoTCP, leitorTerminal, leitorRede, emailPassageiro, carteira)
		case "6":
			registrarReputacao(conexaoTCP, leitorTerminal, leitorRede, carteira)
		case "7":
			menuAuditoria(conexaoTCP, leitorTerminal, leitorRede, carteira.PubKeyHex)
		case "0":
			return
		default:
			fmt.Println("Opção inválida")
		}
	}
}
func enviarRequisicao(conn net.Conn, out *bufio.Reader, op string, payload any) (MensagemResposta, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return MensagemResposta{}, err
	}
	reqBytes, _ := json.Marshal(MensagemRequisicao{Op: op, Data: data})
	if _, err := conn.Write(append(reqBytes, '\n')); err != nil {
		return MensagemResposta{}, err
	}
	resStr, err := out.ReadString('\n')
	if err != nil {
		return MensagemResposta{}, err
	}
	var res MensagemResposta
	if err := json.Unmarshal([]byte(resStr), &res); err != nil {
		return MensagemResposta{}, err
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

func resumoRotaItinerario(it blockchain.ItinerarioLedger) string {
	if len(it.Trechos) == 0 {
		return "sem trechos"
	}
	var partes []string
	for _, tr := range it.Trechos {
		partes = append(partes, fmt.Sprintf("%s->%s [%s | Mot: %s]",
			tr.Origem, tr.Destino, tr.EmpresaID, rotuloUsuario(tr.MotoristaID, tr.MotoristaPubKey)))
	}
	return strings.Join(partes, " + ")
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
		fmt.Printf("[%d] %s | Status: %s | Valor: R$ %.2f\n    Trechos: %s\n",
			i+1, it.ItinerarioID, it.Status, float64(it.ValorTotal)/100.0, resumoRotaItinerario(it))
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

func autenticar(conexaoTCP net.Conn, leitorTerminal, leitorRede *bufio.Reader) string {
	for {
		fmt.Println("\n--- Autenticação Vumbora ---")
		fmt.Print("Email: ")
		email, _ := leitorTerminal.ReadString('\n')
		email = strings.TrimSpace(email)

		fmt.Print("Senha: ")
		senha, _ := leitorTerminal.ReadString('\n')
		senha = strings.TrimSpace(senha)

		res, err := enviarRequisicao(conexaoTCP, leitorRede, "LOGIN", map[string]string{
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
		fmt.Printf(" %s. Tente novamente.\n", res.Msg)
	}
}

func buscarEReservar(conexaoTCP net.Conn, leitorTerminal, leitorRede *bufio.Reader, email string, carteira cripto.ParChaves) {
	fmt.Print("Origem: ")
	origem, _ := leitorTerminal.ReadString('\n')
	origem = strings.TrimSpace(origem)

	fmt.Print("Destino: ")
	destino, _ := leitorTerminal.ReadString('\n')
	destino = strings.TrimSpace(destino)

	fmt.Print("Data da Partida (Dia-Mês): ")
	dataRaw, _ := leitorTerminal.ReadString('\n')
	partes := strings.Split(strings.TrimSpace(dataRaw), "-")
	if len(partes) != 2 {
		fmt.Println("Use o formato DD-MM (ex: 10-12)")
		return
	}

	dataFormatada := fmt.Sprintf("2026-%s-%s", partes[1], partes[0])
	dtPartida, err := time.Parse("2006-01-02", dataFormatada)
	if err != nil {
		fmt.Println("Data inválida.")
		return
	}

	res, err := enviarRequisicao(conexaoTCP, leitorRede, "BUSCAR", map[string]string{
		"origem":  origem,
		"destino": destino,
		"data":    dataFormatada,
	})
	if err != nil {
		fmt.Println("Erro de rede na busca")
		return
	}
	if !res.Ok {
		fmt.Printf("Erro %s\n", res.Msg)
		return
	}

	var itinerarios []roteamento.ItinerarioComposto
	_ = json.Unmarshal(res.Res, &itinerarios)
	if len(itinerarios) == 0 {
		fmt.Println("Nenhum itinerário encontrado para esta data/rota.")
		return
	}

	fmt.Println("\nItinerários Encontrados:")
	for i, it := range itinerarios {
		fmt.Printf("[%d] Itinerário %s | Valor Total: R$ %.2f\n", i+1, it.ItinerarioID, it.ValorTotal)
		for _, tr := range it.Trechos {
			fmt.Printf("    Trecho [%s - %s]: %s -> %s (R$ %.2f) | Motorista: %s\n",
				tr.EmpresaID, tr.CaronaID, tr.CidadeOrigem, tr.CidadeDestino, tr.Valor,
				rotuloUsuario(tr.MotoristaID, tr.MotoristaPubKey))
		}
	}

	fmt.Print("\nDigite o número do itinerário para reservar (ou 0 para cancelar): ")
	escolhaStr, _ := leitorTerminal.ReadString('\n')
	escolha, _ := strconv.Atoi(strings.TrimSpace(escolhaStr))

	if escolha < 1 || escolha > len(itinerarios) {
		return
	}

	escolhido := itinerarios[escolha-1]
	var trechosEscrow []blockchain.TrechoEscrow
	for _, tr := range escolhido.Trechos {
		if tr.MotoristaPubKey == "" {
			fmt.Printf("Aviso: motorista %s sem PubKey registrada na carona %s.\n", tr.MotoristaID, tr.CaronaID)
			return
		}
		trechosEscrow = append(trechosEscrow, blockchain.TrechoEscrow{
			EmpresaID:       tr.EmpresaID,
			CaronaID:        tr.CaronaID,
			MotoristaID:     tr.MotoristaID,
			MotoristaPubKey: tr.MotoristaPubKey,
			Origem:          tr.CidadeOrigem,
			Destino:         tr.CidadeDestino,
			ValorCentavos:   int64(math.Round(tr.Valor * 100)),
		})
	}

	itinLedgerID := fmt.Sprintf("ITIN-%d", time.Now().UnixNano())
	txEscrow, err := assinarTx(conexaoTCP, leitorRede, carteira, blockchain.TxReservarEscrow, blockchain.PayloadReservarEscrow{
		ItinerarioID: itinLedgerID,
		PassageiroID: email,
		DataPartida:  dtPartida.Add(12 * time.Hour).Unix(),
		Trechos:      trechosEscrow,
	})
	if err != nil {
		fmt.Printf("Erro ao assinar transação de escrow: %v\n", err)
		return
	}

	resFinal, err := enviarRequisicao(conexaoTCP, leitorRede, "RESERVAR", map[string]any{
		"caronaid":     escolhido.ItinerarioID,
		"origem":       origem,
		"destino":      destino,
		"passageiroid": email,
		"tx_escrow":    txEscrow,
	})
	if err != nil {
		fmt.Printf("Erro de rede na reserva: %v\n", err)
		return
	}
	if resFinal.Ok {
		fmt.Printf("Reserva e Escrow confirmados com sucesso!\nItinerário salvo no ledger: %s\n", itinLedgerID)
	} else {
		fmt.Printf("Falha na reserva: %s\n", resFinal.Msg)
	}
}

func listarMinhasViagens(conn net.Conn, out *bufio.Reader, email, pubKey string) {
	res, err := enviarRequisicao(conn, out, "MINHASVIAGENS", map[string]string{"passageiroid": email})
	if err != nil || !res.Ok {
		fmt.Printf("Erro do servidor: %v %s\n", err, res.Msg)
		return
	}

	var viagens []roteamento.MinhaViagem
	_ = json.Unmarshal(res.Res, &viagens)
	if len(viagens) == 0 {
		fmt.Println("Você ainda não tem nenhuma viagem confirmada.")
	} else {
		fmt.Println("\n--- MINHAS VIAGENS CONFIRMADAS (ASSENTOS) ---")
		for _, v := range viagens {
			fmt.Printf("• Carona %s | Motorista: %s | Data: %s | %s -> %s | Valor: R$ %.2f\n",
				v.CaronaID, v.MotoristaID, v.Data, v.Origem, v.Destino, v.Valor)
		}
	}

	itins, err := obterMeusItinerarios(conn, out, pubKey)
	if err == nil && len(itins) > 0 {
		fmt.Println("\n--- MEUS ITINERÁRIOS NA BLOCKCHAIN ---")
		for i, it := range itins {
			fmt.Printf("[%d] %s | Status: %s | Total: R$ %.2f\n    %s\n",
				i+1, it.ItinerarioID, it.Status, float64(it.ValorTotal)/100.0, resumoRotaItinerario(it))
		}
	}
}

func menuCarteira(conn net.Conn, in, out *bufio.Reader, pubKey string) {
	conta, err := consultarConta(conn, out, pubKey)
	if err != nil {
		fmt.Printf("Erro ao consultar conta: %v\n", err)
		return
	}
	fmt.Printf("\n--- CARTEIRA BLOCKCHAIN ---\nPubKey: %s\nSaldo Disponível: R$ %.2f\nSaldo em Escrow:  R$ %.2f\nNonce atual:      %d\n",
		conta.PubKey, float64(conta.SaldoDisponivel)/100.0, float64(conta.SaldoBloqueado)/100.0, conta.Nonce)

	fmt.Print("\nDeseja solicitar recarga de créditos? (s/n): ")
	resp, _ := in.ReadString('\n')
	if strings.ToLower(strings.TrimSpace(resp)) != "s" {
		return
	}

	fmt.Print("Valor da recarga em R$ (ex: 100.00): ")
	valStr, _ := in.ReadString('\n')
	val, err := strconv.ParseFloat(strings.TrimSpace(valStr), 64)
	if err != nil || val <= 0 {
		fmt.Println("Valor inválido.")
		return
	}

	res, err := enviarRequisicao(conn, out, "EMITIR_CREDITO", map[string]any{
		"destino_pubkey": pubKey,
		"valor_centavos": int64(math.Round(val * 100)),
		"motivo":         "recarga via empresa",
	})
	if err != nil {
		fmt.Printf("Erro de rede: %v\n", err)
		return
	}
	fmt.Println(res.Msg)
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
		fmt.Printf("Erro ao assinar: %v\n", err)
		return
	}
	res, err := enviarRequisicao(conn, out, "CONCLUIR_VIAGEM", tx)
	if err != nil {
		fmt.Printf("Erro de rede: %v\n", err)
		return
	}
	fmt.Println(res.Msg)
}

func cancelarItinerario(conn net.Conn, in, out *bufio.Reader, email string, carteira cripto.ParChaves) {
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
		fmt.Printf("Erro ao assinar: %v\n", err)
		return
	}
	res, err := enviarRequisicao(conn, out, "CANCELAR_ITINERARIO", map[string]any{
		"tx":           tx,
		"passageiroid": email,
	})
	if err != nil {
		fmt.Printf("Erro de rede: %v\n", err)
		return
	}
	fmt.Println(res.Msg)
}

func registrarReputacao(conn net.Conn, in, out *bufio.Reader, carteira cripto.ParChaves) {
	fmt.Println("[1] Avaliar Motorista (nota 1 a 5)")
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
	itin, ok := selecionarItinerario(conn, in, out, carteira.PubKeyHex, filtro, "SELECIONE A VIAGEM")
	if !ok {
		return
	}

	// Extrai motoristas únicos com quem o passageiro efetivamente viajou neste itinerário.
	type opcaoMotorista struct {
		id     string
		pubKey string
		rota   string
	}
	vistos := make(map[string]bool)
	var motoristas []opcaoMotorista
	for _, tr := range itin.Trechos {
		if !vistos[tr.MotoristaPubKey] {
			vistos[tr.MotoristaPubKey] = true
			motoristas = append(motoristas, opcaoMotorista{
				id:     tr.MotoristaID,
				pubKey: tr.MotoristaPubKey,
				rota:   fmt.Sprintf("%s -> %s (%s)", tr.Origem, tr.Destino, tr.EmpresaID),
			})
		}
	}
	if len(motoristas) == 0 {
		fmt.Println("Nenhum motorista encontrado neste itinerário.")
		return
	}

	escolhido := motoristas[0]
	if len(motoristas) > 1 {
		fmt.Println("\nSelecione o motorista deste itinerário:")
		for i, m := range motoristas {
			fmt.Printf("[%d] Motorista: %s | Trecho: %s\n", i+1, rotuloUsuario(m.id, m.pubKey), m.rota)
		}
		fmt.Print("Escolha o motorista (ou 0 para cancelar): ")
		escStr, _ := in.ReadString('\n')
		esc, err := strconv.Atoi(strings.TrimSpace(escStr))
		if err != nil || esc < 1 || esc > len(motoristas) {
			return
		}
		escolhido = motoristas[esc-1]
	} else {
		fmt.Printf("Motorista selecionado automaticamente: %s\n", rotuloUsuario(escolhido.id, escolhido.pubKey))
	}

	if op == "1" {
		fmt.Print("Nota (1-5): ")
		notaStr, _ := in.ReadString('\n')
		nota, _ := strconv.Atoi(strings.TrimSpace(notaStr))
		fmt.Print("Comentário: ")
		com, _ := in.ReadString('\n')

		tx, err := assinarTx(conn, out, carteira, blockchain.TxAvaliar, blockchain.PayloadAvaliar{
			ItinerarioID: itin.ItinerarioID,
			AlvoPubKey:   escolhido.pubKey,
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
		AlvoPubKey:   escolhido.pubKey,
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

func menuAuditoria(conn net.Conn, in, out *bufio.Reader, minhaPubKey string) {
	fmt.Println("[1] Auditar um dos meus Itinerários")
	fmt.Println("[2] Consultar Minha Reputação")
	fmt.Println("[3] Consultar Reputação de Motorista das minhas viagens")
	fmt.Println("[4] Inspecionar Cadeia de Blocos")
	fmt.Print("Opção: ")
	op, _ := in.ReadString('\n')
	op = strings.TrimSpace(op)

	switch op {
	case "1":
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
	case "2":
		exibirReputacao(conn, out, minhaPubKey)
	case "3":
		itin, ok := selecionarItinerario(conn, in, out, minhaPubKey, "", "ESCOLHA A VIAGEM DO MOTORISTA")
		if !ok || len(itin.Trechos) == 0 {
			return
		}
		exibirReputacao(conn, out, itin.Trechos[0].MotoristaPubKey)
	case "4":
		res, err := enviarRequisicao(conn, out, "AUDITAR_CADEIA", map[string]string{})
		if err != nil || !res.Ok {
			fmt.Printf("Erro: %v %s\n", err, res.Msg)
			return
		}
		var blocos []blockchain.Bloco
		_ = json.Unmarshal(res.Res, &blocos)
		fmt.Printf("\n--- CADEIA DE BLOCOS (%d blocos) ---\n", len(blocos))
		for _, bl := range blocos {
			fmt.Printf("Bloco #%d | TXs: %d | Assinaturas: %d | Hash: %s...\n",
				bl.Indice, len(bl.Transacoes), len(bl.Assinaturas), bl.HashBloco[:min(16, len(bl.HashBloco))])
		}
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
		fmt.Println("Nenhum registro de reputação.")
		return
	}
	for _, r := range regs {
		fmt.Printf("• [%s] Itin: %s | Nota: %d | Desc: %s\n", r.Tipo, r.ItinerarioID, r.Nota, r.Descricao)
	}
}
