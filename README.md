# Vumbora — Consórcio Distribuído de Caronas com Blockchain

O **Vumbora** é uma aplicação distribuída para gerenciamento, publicação, busca, reserva atômica, liquidação financeira e gestão de reputação de caronas intermunicipais compartilhadas, desenvolvida em **Go** para o módulo de **Concorrência e Conectividade (TEC502)** da UEFS.

O sistema evoluiu em três marcos arquiteturais:
1. **Problema 1 (Servidor Centralizado):** comunicação via sockets TCP/IP com concorrência local segura via CSP.
2. **Problema 2 (Consórcio Federado P2P):** eliminação do servidor central por meio de empresas regionais autônomas (`EMP_A`, `EMP_B`, `EMP_C`) cooperando via API REST, busca federada multi-salto (BFS), protocolo *Two-Phase Commit* (2PC) com coordenador transiente, Relógios Lógicos de Lamport, prevenção de *deadlock* por ordenação canônica, *leases* com TTL de 3 s e persistência atômica em disco.
3. **Problema 3 (Integração com Blockchain Permissionada Nativa):** inclusão de um livro-razão distribuído (*ledger*) 100% em Go, sem servidor central nem banco de dados compartilhado, responsável pela moeda digital (*token*), bloqueio de créditos em *escrow*, repasse atômico a múltiplos motoristas de empresas distintas, aplicação determinística de regras de cancelamento pela rede, histórico público e imutável de reputação vinculado ao usuário e auditoria independente.

Todo o estado compartilhado em memória — tanto de caronas (`monitorCaronas`) quanto do livro-razão (`monitorLedger`) — segue estritamente o modelo **CSP (*Communicating Sequential Processes*)**, isolado em goroutines monitoras acessadas exclusivamente por canais Go tipados, sem uso de `sync.Mutex`.

---

## Estrutura do Projeto e Pacotes

A organização do repositório segue os padrões idiomáticos de Go (`cmd/` para binários executáveis e `internal/` para lógica de domínio, consenso, roteamento e rede):

```text
vumbora/
├── cmd/
│   ├── servidor/                         # Nó completo da empresa (TCP clientes + REST 2PC + Blockchain P2P)
│   │   └── main.go
│   ├── motorista/                        # CLI do Motorista com carteira Ed25519 local
│   │   └── main.go
│   ├── passageiro/                       # CLI do Passageiro com carteira Ed25519 local
│   │   └── main.go
│   ├── simulador/                        # Simulador autônomo de carga concorrente multi-empresa
│   │   └── main.go
│   └── testeconcorrencia/                # Teste de carga e race conditions local
│       └── main.go
├── internal/
│   ├── cripto/                           # Criptografia Ed25519, SHA-256 e persistência de carteira local
│   │   └── chaves.go
│   ├── blockchain/                       # Camada completa de Blockchain Permissionada (PoA com Quórum)
│   │   ├── modelos.go                    # Structs Bloco, Transacao, Payloads, Conta, Escrow e Reputacao
│   │   ├── estado.go                     # Máquina de estados determinística (financeiro + reputação)
│   │   ├── cadeia.go                     # monitorLedger (CSP), validação integral e persistência atômica
│   │   ├── consenso.go                   # Consenso PoA P2P, coleta de quórum, broadcast, sync e rotas HTTP
│   │   ├── estado_test.go                # Testes unitários de escrow, split, cancelamento tardio e fraude
│   │   └── consenso_test.go              # Testes de consenso PoA, queda/recuperação e adulteração
│   ├── dominio/                          # Modelos de caronas, pré-reservas, Lamport e DTOs REST
│   │   └── modelos.go
│   ├── roteamento/                       # monitorCaronas (CSP), Lamport, 2PC acoplado ao Escrow e BFS
│   │   └── buscador.go
│   └── tcp/                              # Sockets TCP, dispatch JSON, Mux HTTP REST e testes integrados
│       ├── servidor.go
│       ├── consorcio_test.go             # Testes de carga, 2PC, TTL e falhas do consórcio
│       └── blockchain_integracao_test.go # Testes ponta a ponta (2PC + Escrow + Queda + Adulteração)
├── API_REST.md                           # Especificação da API REST e Diagrama de Sequência
├── Dockerfile                            # Build da imagem do servidor com volume /data
├── docker-compose.yml                    # Orquestração híbrida (1 máquina ou 3 máquinas físicas)
├── go.mod                                # Definição do módulo Go
└── README.md
```

### Descrição dos Pacotes

- **`cmd/*`**: Pontos de entrada independentes. `cmd/servidor` inicializa o gerenciador de caronas, a cadeia de blocos, o nó P2P de consenso, o servidor HTTP REST e o listener TCP. `cmd/motorista` e `cmd/passageiro` mantêm a carteira Ed25519 localmente (`wallet_<email>.json`) e assinam todas as transações antes do envio via TCP.
- **`internal/cripto`**: Implementa geração de chaves assimétricas **Ed25519** (aleatória para usuários e determinística para validadores do Bloco Gênesis), assinatura/verificação de bytes canônicos, cálculo de digest **SHA-256** e persistência local de carteiras com permissão restrita (`0600`).
- **`internal/blockchain`**: Núcleo do livro-razão distribuído:
  - `modelos.go`: define blocos encadeados, transações assinadas, valores monetários em inteiros (`int64` em centavos, evitando divergência de ponto flutuante entre nós), contas (`SaldoDisponivel`, `SaldoBloqueado`, `Nonce`), itinerários em *escrow* e registros permanentes de reputação.
  - `estado.go`: máquina de estados determinística que valida assinaturas, nonces e regras de negócio (emissão de créditos, *escrow*, distribuição atômica, cancelamento por prazo e reputação vinculada à viagem).
  - `cadeia.go`: isola a cadeia e o estado mundial no `monitorLedger` (CSP), gera o Bloco Gênesis determinístico, valida cadeias completas desde o bloco 0, realiza persistência atômica (`write-and-rename`) em `/data/chain_emp_x.json` e oferece o gatilho controlado `AdulterarHistoricoLocal` para demonstração ao vivo na arguição.
  - `consenso.go`: implementa o consenso *Proof of Authority* (PoA) com quórum assinado sobre HTTP/1.1 (`DisableKeepAlives: true` e timeout de 1200 ms), sincronização automática com rejeição de cadeias corrompidas e endpoints de auditoria.
- **`internal/dominio`**: Define `Carona` (incluindo `MotoristaPubKey`), `TrechoCarona`, `PreReserva`, ordenação total de Lamport (`TemPrecedenciaSobre`) e contratos REST.
- **`internal/roteamento`**: Mantém `monitorCaronas` (CSP), BFS multi-salto, *leases* de 3 s e o protocolo 2PC acoplado ao *escrow* (`PREPARE` $\rightarrow$ `RESERVAR_ESCROW` na blockchain $\rightarrow$ `COMMIT` ou `ABORT`).
- **`internal/tcp`**: Gerencia o protocolo TCP delimitado por `\n`, acopla as rotas `/consorcio/*` e `/blockchain/*` no mesmo `http.ServeMux` e abriga os testes integrados do consórcio e da blockchain.

---

## Fundamentos de Segurança e Garantias da Blockchain

A confiabilidade financeira e reputacional do Vumbora não depende da honestidade de nenhuma empresa isolada, sendo sustentada por sete mecanismos criptográficos e distribuídos:

1. **Não-Repúdio e Identidade Criptográfica na Origem (Ed25519):**
   A identidade global de cada passageiro e motorista é sua chave pública Ed25519 (`PubKeyHex`), totalmente desvinculada da empresa onde se cadastrou. A chave privada nunca sai do cliente CLI. Toda transação (`RESERVAR_ESCROW`, `CONCLUIR_VIAGEM`, `CANCELAR_ITINERARIO`, `AVALIAR`, `REGISTRAR_OCORRENCIA`) é assinada localmente antes de trafegar pela rede e verificada por todos os validadores. Nenhuma empresa ou usuário consegue gastar créditos alheios, reservar em nome de outro ou forjar avaliações.
2. **Impossibilidade de Gasto Duplo e *Replay Attack* (Nonces Sequenciais):**
   Cada conta no estado mundial mantém um `Nonce` estritamente crescente. A máquina de estados exige `tx.Nonce == conta.Nonce + 1` e `SaldoDisponivel >= ValorTotal`. Reenviar uma transação já confirmada ou tentar gastar o mesmo saldo duas vezes resulta em rejeição determinística imediata.
3. **Escrow Atômico Acoplado ao 2PC e Distribuição Multi-Motorista:**
   Na reserva de um itinerário composto, o coordenador transiente executa:
   - **Fase 1 (`PREPARE`):** trava os assentos em ordem canônica `(EmpresaID, CaronaID)` com Relógio de Lamport.
   - **Comprometimento Financeiro (`RESERVAR_ESCROW`):** submete a transação assinada pelo passageiro ao quórum da blockchain, movendo o valor total (em `int64` centavos) de `SaldoDisponivel` para `SaldoBloqueado`. Se a blockchain recusar (saldo insuficiente, assinatura inválida, gasto duplo ou perda de quórum), o coordenador dispara `ABORT` imediato liberando todos os assentos.
   - **Fase 2 (`COMMIT`):** efetiva os assentos definitivamente.
   - **Liquidação (`CONCLUIR_VIAGEM`):** debita `SaldoBloqueado` e credita **simultaneamente** todos os motoristas de todos os trechos na mesma transição atômica — eliminando a possibilidade de repasse parcial.
4. **Regras de Cancelamento Aplicadas pela Rede:**
   A transação `CANCELAR_ITINERARIO` usa o `Timestamp` determinístico do bloco (nunca o relógio local da máquina) comparado à `DataPartida` do itinerário:
   - **Passageiro com antecedência > 24 horas:** estorno de 100% ao passageiro.
   - **Passageiro com antecedência $\le$ 24 horas (cancelamento tardio):** retenção de 30% por trecho repassada proporcionalmente aos motoristas, estorno do restante (`ValorTotal - totalRetido`, garantindo conservação exata de centavos) e registro permanente `CANCELAMENTO_TARDIO` na reputação do passageiro.
   - **Motorista:** estorno de 100% ao passageiro e registro permanente `CANCELAMENTO_MOTORISTA` na reputação do motorista.
5. **Reputação Portátil, Pública e Vinculada ao Itinerário:**
   Avaliações (nota 1 a 5), ausências no embarque (`AUSENCIA_EMBARQUE`), cancelamentos tardios e denúncias (`DENUNCIA`) ficam indexados pela `PubKeyHex` do alvo em um histórico *append-only*. A rede só aceita `AVALIAR` se o itinerário estiver em estado `CONCLUIDO`, comprova que autor e alvo viajaram juntos naquele itinerário e bloqueia avaliações duplicadas. Migrar de empresa não apaga o passado do usuário, e nenhuma empresa pode editar ou ocultar registros negativos.
6. **Consenso PoA com Quórum Assinado, Tolerância a Queda e Rejeição de Adulteração:**
   - As chaves públicas dos validadores autorizados ficam fixadas na inicialização do consórcio (`VALIDADORES_IDS`).
   - Cada bloco contém `HashAnterior` (encadeamento SHA-256 desde o Gênesis), `HashBloco` e assinaturas Ed25519 de validadores.
   - Um bloco só é válido com pelo menos $Q = \lfloor N/2 \rfloor + 1$ assinaturas de validadores distintos (com 3 empresas, $Q = 2$).
   - **Tolerância a falhas:** se 1 empresa cair, as outras 2 mantêm o quórum ($2/3$) e continuam selando blocos normalmente. Ao voltar, o nó sincroniza via `GET /blockchain/cadeia`.
   - **Rejeição automática de histórico adulterado:** se um nó alterar qualquer dado histórico local (mesmo recalculando `HashBloco` com sua própria chave privada), ele não consegue forjar as assinaturas Ed25519 dos demais validadores nem as assinaturas dos usuários nas transações. Durante a sincronização ou validação de blocos, os nós honestos executam `ValidarCadeiaCompleta` desde o Gênesis e rejeitam automaticamente o histórico corrompido, sem intervenção manual.
7. **Auditabilidade Independente:**
   Qualquer participante pode consultar a cadeia completa, saldos, itinerários ou reputação em qualquer nó ativo da rede, verificando hashes e assinaturas criptográficas de ponta a ponta sem depender de uma empresa específica.

---

## Protocolos de Aplicação (TCP, REST Consórcio e REST Blockchain)

### 1. Protocolo Cliente-Servidor (Sockets TCP delimitados por `\n`)

- **Requisição:** `{"op": "NOME_OP", "data": { ... }}`
- **Resposta:** `{"ok": true, "msg": "...", "res": { ... }}`

| Operação (`op`) | Camada | Papel | Payload (`data`) |
| --- | --- | --- | --- |
| `LOGIN` | Consórcio | Autenticação inicial do socket | `{"email": string, "senha": string}` |
| `PUBLICAR` | Consórcio | Publicação de carona com identidade criptográfica | `{"motoristaid": string, "motoristapubkey": string, "data": string, "preco": float, "assentos": int, "rota": [string]}` |
| `BUSCAR` | Consórcio | Busca distribuída BFS no consórcio | `{"origem": string, "destino": string, "data": string}` |
| `RESERVAR` | 2PC + Ledger | Reserva atômica acoplada à transação `RESERVAR_ESCROW` | `{"caronaid": string, "origem": string, "destino": string, "passageiroid": string, "tx_escrow": Transacao}` |
| `MINHASVIAGENS` | Consórcio | Consulta distribuída de reservas do passageiro | `{"passageiroid": string}` |
| `MINHASCARONAS` | Consórcio | Painel de caronas ativas do motorista | `{"motoristaid": string}` |
| `CANCELARRESERVA` | Consórcio | Liberação direta de assento (legado P2) | `{"caronaid": string, "origem": string, "destino": string, "passageiroid": string}` |
| `CANCELARTRECHO` | Consórcio | Cancelamento de segmento pelo motorista | `{"caronaid": string, "motoristaid": string, "origem": string, "destino": string}` |
| `CANCELAR` | Consórcio | Cancelamento integral da carona | `{"caronaid": string, "motoristaid": string}` |
| `EMITIR_CREDITO` | Blockchain | Emissão de tokens pelo nó validador (recarga) | `{"destino_pubkey": string, "valor_centavos": int64, "motivo": string}` |
| `SALDO` | Blockchain | Consulta de saldo disponível, bloqueado (escrow) e nonce | `{"pubkey": string}` |
| `CONCLUIR_VIAGEM` | Blockchain | Libera escrow e paga todos os motoristas atomicamente | `Transacao` assinada (`CONCLUIR_VIAGEM`) |
| `CANCELAR_ITINERARIO` | Blockchain | Aplica regra de cancelamento da rede e libera assentos | `{"tx": Transacao, "passageiroid": string}` |
| `AVALIAR` | Blockchain | Registra avaliação (1–5) após conclusão da viagem | `Transacao` assinada (`AVALIAR`) |
| `OCORRENCIA` | Blockchain | Registra ausência no embarque ou denúncia permanente | `Transacao` assinada (`REGISTRAR_OCORRENCIA`) |
| `REPUTACAO` | Blockchain | Consulta histórico público de reputação por `PubKey` | `{"pubkey": string}` |
| `AUDITAR_ITINERARIO` | Blockchain | Audita estado completo e valores de um itinerário | `{"itinerario_id": string}` |
| `AUDITAR_CADEIA` | Blockchain | Retorna todos os blocos selados da cadeia local | `{}` |
| `ADULTERAR_DEMO` | Blockchain | Simula adulteração local de um bloco para arguição | `{"indice_bloco": uint64, "recalcular_hash": bool}` |

### 2. Protocolo Inter-Servidores — API REST do Consórcio (2PC e BFS)

| Método e Recurso | Papel no Consórcio | Códigos HTTP |
| --- | --- | --- |
| `GET /consorcio/caronas?data=YYYY-MM-DD` | Exporta caronas ativas da empresa para montagem do grafo BFS | `200 OK` |
| `POST /consorcio/reservas/preparar` | **Fase 1 do 2PC (`PREPARE`)**: pré-reserva com TTL de 3 s e precedência de Lamport | `200 OK`, `409 Conflict` |
| `POST /consorcio/reservas/confirmar` | **Fase 2 do 2PC (`COMMIT`)**: efetiva a reserva definitivamente e grava em disco | `200 OK`, `409 Conflict` |
| `POST /consorcio/reservas/abortar` | **Fase 2 do 2PC (`ABORT`)**: desfaz pré-reserva ou executa rollback compensatório | `200 OK` |
| `POST /consorcio/reservas/cancelar` | Cancela reserva confirmada em empresa parceira | `200 OK`, `409 Conflict` |

### 3. Protocolo Inter-Servidores — API REST da Blockchain (Consenso P2P e Auditoria)

```text
  [Proponente: EMP_A]                  [Peer: EMP_B]                [Peer: EMP_C]
          |                                  |                            |
          |-- 1. GET /blockchain/cadeia ---->| (Sincroniza se atrasado)   |
          |-- 2. POST /blockchain/propor --->|                            |
          |-- 2. POST /blockchain/propor -------------------------------->|
          |<-- 3. HTTP 200 + Sig Ed25519 ----|                            |
          |<-- 3. HTTP 200 + Sig Ed25519 ---------------------------------|
   [Atingiu Quórum 2/3 -> Persiste local]                                 |
          |-- 4. POST /blockchain/confirmar ->|                           |
          |-- 4. POST /blockchain/confirmar ----------------------------->|
```

| Método e Recurso | Papel na Rede Blockchain | Códigos HTTP |
| --- | --- | --- |
| `POST /blockchain/propor` | Valida bloco candidato em clone do estado e devolve assinatura Ed25519 de endosso | `200 OK`, `409 Conflict` |
| `POST /blockchain/confirmar` | Recebe bloco selado com quórum, valida novamente e anexa na cadeia local | `200 OK`, `409 Conflict` |
| `GET /blockchain/cadeia` | Expõe a cadeia completa (`[]Bloco`) para sincronização pós-queda e auditoria | `200 OK` |
| `GET /blockchain/auditoria/conta?pubkey=<HEX>` | Retorna saldo disponível, escrow, nonce e reputação de qualquer usuário | `200 OK` |
| `GET /blockchain/auditoria/itinerario?id=<ID>` | Retorna o ciclo de vida financeiro completo de um itinerário | `200 OK`, `404 Not Found` |

---

## Pré-requisitos

- **Go** versão 1.21 ou superior instalada.
- **Docker** e **Docker Compose** (para execução isolada das empresas em contêineres).
- Acesso à rede local (para execução distribuída em 3 computadores distintos no laboratório).

---

## Como Executar

### Modo 1: Emulação em 1 Única Máquina via Docker Compose

O `docker-compose.yml` sobe simultaneamente **3 contêineres isolados** com volumes independentes (`/data/emp_x.json` e `/data/chain_emp_x.json`):
- **Empresa A (`EMP_A`)**: TCP `localhost:8080` | REST & Blockchain `http://localhost:8081`
- **Empresa B (`EMP_B`)**: TCP `localhost:8090` | REST & Blockchain `http://localhost:8091`
- **Empresa C (`EMP_C`)**: TCP `localhost:8100` | REST & Blockchain `http://localhost:8101`

**1. Subir os 3 nós do consórcio:**
```bash
docker compose up --build -d
```

**2. Acompanhar logs de consenso e 2PC (opcional):**
```bash
docker compose logs -f
```

**3. Conectar os clientes CLI (cada cliente conecta-se à sua própria empresa):**
```bash
# Empresa A (porta 8080)
go run ./cmd/motorista localhost:8080
go run ./cmd/passageiro localhost:8080

# Empresa B (porta 8090)
go run ./cmd/motorista localhost:8090
go run ./cmd/passageiro localhost:8090

# Empresa C (porta 8100)
go run ./cmd/motorista localhost:8100
go run ./cmd/passageiro localhost:8100
```

> **Atenção ao conectar clientes de outra máquina na rede:** informe o IP real da máquina que hospeda o contêiner em vez de `localhost` (ex.: `go run ./cmd/passageiro 172.16.10.11:8080`).

---

### Modo 2: Laboratório Distribuído (3 Computadores Físicos)

Cada computador executa exatamente 1 contêiner de empresa, apontando para os IPs dos demais via `URL_EMP_A`, `URL_EMP_B` e `URL_EMP_C`:

**1. Descubra o IP de cada bancada com `hostname -I`** (ex.: Máquina 1 = `172.16.10.11`, Máquina 2 = `172.16.10.12`, Máquina 3 = `172.16.10.13`).

**2. Suba cada nó em sua respectiva máquina:**

- **Máquina 1 (`EMP_A`):**
```bash
URL_EMP_B=[http://172.16.10.12:8091](http://172.16.10.12:8091) URL_EMP_C=[http://172.16.10.13:8101](http://172.16.10.13:8101) docker compose up --build -d empresa-a
```

- **Máquina 2 (`EMP_B`):**
```bash
URL_EMP_A=[http://172.16.10.11:8081](http://172.16.10.11:8081) URL_EMP_C=[http://172.16.10.13:8101](http://172.16.10.13:8101) docker compose up --build -d empresa-b
```

- **Máquina 3 (`EMP_C`):**
```bash
URL_EMP_A=[http://172.16.10.11:8081](http://172.16.10.11:8081) URL_EMP_B=[http://172.16.10.12:8091](http://172.16.10.12:8091) docker compose up --build -d empresa-c
```

**3. Conecte os clientes apontando para o IP da respectiva empresa:**
```bash
go run ./cmd/motorista 172.16.10.11:8080
go run ./cmd/motorista 172.16.10.12:8090
go run ./cmd/passageiro 172.16.10.11:8080
```

---

### Modo 3: Execução Nativa com Go (Sem Docker, em 3 Terminais)

**Terminal 1 (`EMP_A`):**
```bash
EMPRESA_ID=EMP_A TCP_ADDR=:8080 HTTP_ADDR=:8081 DATA_FILE=emp_a.json CHAIN_FILE=chain_emp_a.json VALIDADORES_IDS=EMP_A,EMP_B,EMP_C PEERS="EMP_B=http://localhost:8091,EMP_C=http://localhost:8101" go run ./cmd/servidor
```

**Terminal 2 (`EMP_B`):**
```bash
EMPRESA_ID=EMP_B TCP_ADDR=:8090 HTTP_ADDR=:8091 DATA_FILE=emp_b.json CHAIN_FILE=chain_emp_b.json VALIDADORES_IDS=EMP_A,EMP_B,EMP_C PEERS="EMP_A=http://localhost:8081,EMP_C=http://localhost:8101" go run ./cmd/servidor
```

**Terminal 3 (`EMP_C`):**
```bash
EMPRESA_ID=EMP_C TCP_ADDR=:8100 HTTP_ADDR=:8101 DATA_FILE=emp_c.json CHAIN_FILE=chain_emp_c.json VALIDADORES_IDS=EMP_A,EMP_B,EMP_C PEERS="EMP_A=http://localhost:8081,EMP_B=http://localhost:8091" go run ./cmd/servidor
```

---

## Guia de Uso (Fluxo Completo com Blockchain)

1. **Publicação de Trechos em Empresas Distintas (`cmd/motorista`):**
   - Ao autenticar, o CLI cria/carrega a carteira Ed25519 local (`wallet_<email>.json`) e exibe a `PubKey`.
   - No menu `[1] Publicar Carona`, o motorista da `EMP_A` publica `Salvador, Feira` e o motorista da `EMP_B` publica `Feira, Serrinha` para a mesma data.
2. **Recarga de Créditos (`cmd/passageiro`):**
   - No menu `[3] Carteira: Saldo e Recarga de Créditos`, o passageiro visualiza seu saldo e solicita emissão de tokens pela sua empresa (`EMITIR_CREDITO`), selada na blockchain por quórum.
3. **Busca e Reserva Atômica com Escrow (`cmd/passageiro`):**
   - No menu `[1] Buscar e Reservar Carona (2PC + Escrow)`, informe origem (`Salvador`), destino (`Serrinha`) e data.
   - O cliente monta e assina localmente a transação `RESERVAR_ESCROW` com todos os trechos e `MotoristaPubKey`. O servidor executa `PREPARE` $\rightarrow$ consenso da blockchain $\rightarrow$ `COMMIT`, retornando o `ID do Itinerário no Ledger` (`ITIN-...`).
4. **Conclusão da Viagem e Split Atômico:**
   - No menu `[4]` (passageiro) ou `[6]` (motorista), informe o `ITIN-...` para assinar `CONCLUIR_VIAGEM`. O saldo em *escrow* é debitado e creditado simultaneamente aos motoristas da `EMP_A` e da `EMP_B`.
5. **Cancelamento pela Rede:**
   - No menu `[5]` (passageiro) ou `[7]` (motorista), informe o `ITIN-...`. A rede aplica automaticamente o estorno integral (> 24 h) ou a retenção de 30% + registro de cancelamento tardio ($\le$ 24 h).
6. **Reputação e Auditoria:**
   - Utilize o menu de avaliação/ocorrência para gravar notas (1–5), ausências ou denúncias vinculadas ao `ITIN-...`.
   - Consulte diretamente qualquer nó via HTTP para auditoria independente:
   ```bash
   curl http://localhost:8081/blockchain/cadeia
   curl "http://localhost:8081/blockchain/auditoria/conta?pubkey=<PUBKEY_HEX>"
   curl "http://localhost:8081/blockchain/auditoria/itinerario?id=<ITINERARIO_ID>"
   ```

---

## Testes Automatizados (Suíte Completa)

Para executar **todos os testes do projeto** (máquina de estados da blockchain, consenso PoA, concorrência 2PC/Lamport do consórcio e integração ponta a ponta com queda e adulteração), execute na raiz do repositório:

```bash
go test ./... -v
```

### O que `go test ./... -v` valida

| Pacote / Arquivo | Cenários Validados Automaticamente |
| --- | --- |
| `internal/blockchain/estado_test.go` | Emissão de créditos, *escrow* multi-empresa, bloqueio de gasto duplo/*replay* por *nonce*, distribuição atômica simultânea aos motoristas, cancelamento tardio ($\le 24\text{h}$ com retenção de 30% e penalidade), bloqueio de avaliação por quem não viajou, bloqueio de avaliação duplicada e rejeição de assinatura Ed25519 forjada. |
| `internal/blockchain/consenso_test.go` | Formação de cluster HTTP de 3 nós (`EMP_A`, `EMP_B`, `EMP_C`), selagem de blocos por quórum PoA ($2/3$), continuidade da rede com queda de `EMP_C`, sincronização automática pós-retorno e rejeição automática de cadeia com bloco adulterado (mesmo com hash recalculado pelo nó malicioso). |
| `internal/tcp/consorcio_test.go` | Disputa concorrente de 30 goroutines pelo último assento em 3 empresas (zero *overbooking* e precedência de Lamport), injeção de queda no meio do 2PC com *rollback* imediato, expiração de pré-reservas por TTL de 3 s e recuperação de estado em disco. |
| `internal/tcp/blockchain_integracao_test.go` | Fluxo ponta a ponta completo acoplando BFS + 2PC + `RESERVAR_ESCROW` + queda de `EMP_C` + `CONCLUIR_VIAGEM` com *split* atômico + reputação replicada + adulteração local em `EMP_C` rejeitada pelos pares + *rollback* imediato do 2PC quando o *escrow* falha por saldo insuficiente. |

Para compilar todos os binários e verificar integridade do módulo:
```bash
go build ./...
```

---

## Roteiro de Demonstração ao Vivo (Arguição — Queda e Adulteração)

1. **Subir os 3 nós em contêineres:** `docker compose up --build -d`.
2. **Operação normal:** realizar recarga, publicação em `EMP_A` e `EMP_B`, reserva multi-trecho (2PC + *escrow*) e conclusão com pagamento simultâneo aos dois motoristas.
3. **Interrupção de nó:** derrubar `EMP_C`:
   ```bash
   docker stop vumbora-empresa-c
   ```
   Realizar novas transações (ex.: avaliação ou nova reserva) em `EMP_A`/`EMP_B` comprovando operação contínua com quórum $2/3$.
4. **Recuperação automática:** religar `EMP_C` e confirmar a sincronização da cadeia:
   ```bash
   docker start vumbora-empresa-c
   curl http://localhost:8101/blockchain/cadeia
   ```
5. **Simulação de adulteração e rejeição automática:** executar o teste integrado ou disparar o comando `ADULTERAR_DEMO` em um nó isolado e observar nos logs dos peers honestos a mensagem `Cadeia de EMP_X REJEITADA na sincronizacao`:
   ```bash
   go test ./internal/tcp -run TestFluxoIntegrado2PCEscrowSplitQuedaEAdulteracao -v
   ```
