# Especificação da API REST do Consórcio Vumbora (VaiJunto)

## 1. Visão Geral
Os servidores das empresas integrantes do consórcio comunicam-se exclusivamente via protocolo HTTP/1.1 sob arquitetura REST com payloads codificados em JSON (`Content-Type: application/json`), utilizando `DisableKeepAlives: true` e timeouts estritos para isolar nós indisponíveis. Não existe servidor central, coordenador fixo nem armazenamento compartilhado entre as instâncias.

A API REST unificada (`NovoMuxREST`) atende duas camadas complementares no mesmo servidor HTTP de cada empresa:
1. **Camada de Consórcio (`/consorcio/*`):** busca federada (BFS) e coordenação atômica de assentos via *Two-Phase Commit* (2PC). Para ordenação total e sincronização causal de eventos sem dependência de relógios físicos (NTP), todas as requisições e respostas desta camada trafegam o contador lógico de Lamport no campo `lamportts`, atualizado pela regra `L_local = max(L_local, L_remoto) + 1`.
2. **Camada de Blockchain Permissionada (`/blockchain/*`):** consenso *Proof of Authority* (PoA) com quórum assinado (Ed25519), replicação de blocos, sincronização pós-queda com rejeição automática de históricos adulterados e endpoints públicos de auditoria independente.

---

## 2. Recursos e Endpoints do Consórcio

### 2.1. Consulta de Caronas Disponíveis na Empresa Parceira
Retorna as caronas ativas gerenciadas localmente pela empresa consultada para composição de itinerários federados no grafo de busca em largura (BFS). As pré-reservas temporárias ativas já são contabilizadas no campo `assentosocupados` exportado, e o campo `motoristapubkey` identifica criptograficamente o motorista destinatário dos créditos no *escrow*.

- **Método e Caminho:** `GET /consorcio/caronas`
- **Parâmetros de Query (Opcionais):**
  - `data`: Filtra as caronas ativas pela data de partida no formato `YYYY-MM-DD` (ex.: `2026-12-10`).
  - `lamportts`: Estampa lógica atual do servidor solicitante (inteiro sem sinal de 64 bits).
- **Códigos de Retorno:**
  - `200 OK`: Lista de caronas ativas retornada com sucesso.
  - `405 Method Not Allowed`: Método HTTP diferente de `GET`.
- **Exemplo de Resposta (`200 OK`):**

```json
{
  "empresaid": "EMP_B",
  "lamportts": 14,
  "caronas": [
    {
      "empresaid": "EMP_B",
      "motoristaid": "mot_b@vaijunto.com",
      "motoristapubkey": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
      "id": "EMP_B-C1",
      "datapartida": "2026-12-10T00:00:00Z",
      "assentosdisponiveis": 2,
      "valorportrecho": 60.0,
      "trechos": [
        {
          "cidadeorigem": "Feira",
          "cidadedestino": "Conquista",
          "assentosocupados": 1,
          "passageiros": ["pass1@email.com"],
          "cancelado": false
        }
      ],
      "veiculo": {
        "placa": "",
        "modelo": "",
        "capacidadetotal": 0
      },
      "ativa": true
    }
  ]
}
```

---

### 2.2. Fase 1 do 2PC: Pré-Reserva de Trecho (`PREPARE`)
Solicita o bloqueio temporário (*lease* com tempo de vida `TTL = 3s`) de um assento em todos os subtrechos compreendidos entre `origem` e `destino` de uma carona específica.

- **Método e Caminho:** `POST /consorcio/reservas/preparar`
- **Critério de Precedência e Preempção:**
  1. Se houver assento livre (`assentosocupados + len(prereservas) < assentosdisponiveis`), registra a pré-reserva com expiração em 3 segundos.
  2. Se a capacidade estiver esgotada por reservas definitivas (`assentosocupados >= assentosdisponiveis`), rejeita imediatamente com `409 Conflict`.
  3. Se o último assento estiver retido apenas por uma pré-reserva ainda não confirmada (`T_atual`), compara-se a tupla `(lamportts, empresacoord, txid)` da requisição recebida com a de `T_atual`. Se a nova transação tiver menor valor de `lamportts` (ou, em caso de empate, menor `empresacoord` lexicográfico), ela preempta `T_atual` e assume a pré-reserva.
- **Corpo da Requisição:**

```json
{
  "txid": "TX-EMP_A-15-1729380000",
  "caronaid": "EMP_B-C1",
  "origem": "Feira",
  "destino": "Conquista",
  "passageiroid": "caike@uefs.br",
  "empresacoord": "EMP_A",
  "lamportts": 15
}
```

- **Códigos de Retorno:**
  - `200 OK`: Pré-reserva concedida e bloqueada temporariamente por 3 segundos.
  - `400 Bad Request`: Payload JSON malformado.
  - `405 Method Not Allowed`: Método HTTP diferente de `POST`.
  - `409 Conflict`: Assento indisponível ou bloqueado por transação concorrente de maior precedência lógica.
- **Corpo da Resposta (`200 OK` ou `409 Conflict`):**

```json
{
  "ok": true,
  "msg": "pre-reserva registrada",
  "empresaid": "EMP_B",
  "lamportts": 16
}
```

---

### 2.3. Fase 2 do 2PC: Confirmação Definitiva (`COMMIT`)
Converte uma pré-reserva ativa (identificada por `txid`) em reserva definitiva, incrementando `assentosocupados`, anexando `passageiroid` à lista de passageiros dos subtrechos e persistindo atomicamente o estado em disco (`DATA_FILE`). No fluxo com blockchain ativa, só é disparada após a transação `RESERVAR_ESCROW` ser selada por quórum.

- **Método e Caminho:** `POST /consorcio/reservas/confirmar`
- **Corpo da Requisição:**

```json
{
  "txid": "TX-EMP_A-15-1729380000",
  "caronaid": "EMP_B-C1",
  "origem": "Feira",
  "destino": "Conquista",
  "passageiroid": "caike@uefs.br",
  "empresacoord": "EMP_A",
  "lamportts": 18
}
```

- **Códigos de Retorno:**
  - `200 OK`: Reserva confirmada definitivamente e sincronizada em disco.
  - `400 Bad Request`: Payload JSON malformado.
  - `405 Method Not Allowed`: Método HTTP diferente de `POST`.
  - `409 Conflict`: Pré-reserva expirada por TTL ou preemptada por outra transação antes do recebimento do `COMMIT`.
- **Corpo da Resposta (`200 OK`):**

```json
{
  "ok": true,
  "msg": "reserva confirmada",
  "empresaid": "EMP_B",
  "lamportts": 19
}
```

---

### 2.4. Fase 2 do 2PC: Aborto e Rollback Transacional (`ABORT`)
Remove imediatamente a pré-reserva associada ao `txid` (ou reverte a reserva definitiva caso acionado como compensação por falha parcial de outro nó na Fase 2 ou recusa do `RESERVAR_ESCROW` na blockchain), liberando o assento e atualizando o arquivo de persistência se necessário. Operação idempotente.

- **Método e Caminho:** `POST /consorcio/reservas/abortar`
- **Corpo da Requisição:**

```json
{
  "txid": "TX-EMP_A-15-1729380000",
  "caronaid": "EMP_B-C1",
  "origem": "Feira",
  "destino": "Conquista",
  "passageiroid": "caike@uefs.br",
  "empresacoord": "EMP_A",
  "lamportts": 20
}
```

- **Códigos de Retorno:**
  - `200 OK`: Transação abortada e assento liberado com sucesso.
  - `400 Bad Request`: Payload JSON malformado.
  - `405 Method Not Allowed`: Método HTTP diferente de `POST`.
- **Corpo da Resposta (`200 OK`):**

```json
{
  "ok": true,
  "msg": "transacao abortada e assento liberado",
  "empresaid": "EMP_B",
  "lamportts": 21
}
```

---

### 2.5. Cancelamento Posterior de Reserva Federada (`CANCEL`)
Permite liberar o assento de uma reserva já confirmada em empresa parceira (acionado também após a selagem da transação `CANCELAR_ITINERARIO` na blockchain).

- **Método e Caminho:** `POST /consorcio/reservas/cancelar`
- **Corpo da Requisição:**

```json
{
  "txid": "CANCEL-caike@uefs.br",
  "caronaid": "EMP_B-C1",
  "origem": "Feira",
  "destino": "Conquista",
  "passageiroid": "caike@uefs.br",
  "empresacoord": "EMP_A",
  "lamportts": 25
}
```

- **Códigos de Retorno:**
  - `200 OK`: Reserva localizada, removida e assento devolvido ao estoque com atualização em disco.
  - `400 Bad Request`: Payload JSON malformado.
  - `409 Conflict`: Reserva não encontrada para o passageiro informado nos trechos especificados.
- **Corpo da Resposta (`200 OK`):**

```json
{
  "ok": true,
  "msg": "",
  "empresaid": "EMP_B",
  "lamportts": 26
}
```

---

## 3. Recursos e Endpoints da Blockchain Permissionada (PoA e Auditoria)

### 3.1. Fase 1 do Consenso PoA: Proposição e Endosso de Bloco
Recebe um bloco candidato montado pelo nó proponente, verifica `indice`, `hash_anterior`, assinatura do proponente, `hash_bloco` (SHA-256) e reexecuta todas as transações em um clone do `EstadoMundial`. Se válido, devolve a assinatura Ed25519 do nó validador sobre `hash_bloco`.

- **Método e Caminho:** `POST /blockchain/propor`
- **Corpo da Requisição (`Bloco` candidato):**

```json
{
  "indice": 2,
  "timestamp": 1765119600,
  "hash_anterior": "4e07408562bedb8b60ce05c1decfe3ad16b72230967de01f640b7e4729b49fce",
  "proponente": "<PUBKEY_VAL_EMP_A>",
  "transacoes": [
    {
      "id": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
      "tipo": "RESERVAR_ESCROW",
      "remetente_pubkey": "<PUBKEY_PASSAGEIRO>",
      "nonce": 1,
      "timestamp": 1765119598,
      "payload": {
        "itinerario_id": "ITIN-1765119598",
        "data_partida": 1765368000,
        "trechos": [
          {
            "empresa_id": "EMP_A",
            "carona_id": "EMP_A-C1",
            "motorista_pubkey": "<PUBKEY_MOT_A>",
            "origem": "Salvador",
            "destino": "Feira",
            "valor_centavos": 3000
          }
        ]
      },
      "assinatura": "<SIG_ED25519_PASSAGEIRO>"
    }
  ],
  "hash_bloco": "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b",
  "assinaturas": {
    "<PUBKEY_VAL_EMP_A>": "<SIG_ED25519_VAL_EMP_A>"
  }
}
```

- **Códigos de Retorno:**
  - `200 OK`: Bloco candidato validado e endossado com assinatura Ed25519.
  - `400 Bad Request`: Payload JSON malformado.
  - `405 Method Not Allowed`: Método HTTP diferente de `POST`.
  - `409 Conflict`: Bloco rejeitado (hash divergente, assinatura inválida, nonce incorreto, saldo insuficiente ou regra de negócio violada).
- **Corpo da Resposta (`200 OK`):**

```json
{
  "ok": true,
  "validador": "<PUBKEY_VAL_EMP_B>",
  "assinatura": "<SIG_ED25519_VAL_EMP_B>"
}
```

---

### 3.2. Fase 2 do Consenso PoA: Confirmação e Replicação de Bloco Selado
Recebe um bloco já selado contendo pelo menos $Q = \lfloor N/2 \rfloor + 1$ assinaturas válidas de validadores autorizados (2 de 3 empresas). Valida integralmente o bloco e o quórum, aplica as transações no estado oficial do `monitorLedger` e persiste atomicamente em disco (`CHAIN_FILE`). Caso o bloco recebido possua índice superior a `ultimo.Indice + 1`, dispara sincronização assíncrona com os peers.

- **Método e Caminho:** `POST /blockchain/confirmar`
- **Corpo da Requisição:** Mesmo objeto `Bloco` da seção 3.1 contendo o mapa `assinaturas` com quórum completo ($\ge 2$ validadores).
- **Códigos de Retorno:**
  - `200 OK`: Bloco selado aceito e persistido (idempotente para bloco já presente no topo).
  - `400 Bad Request`: Payload JSON malformado.
  - `405 Method Not Allowed`: Método HTTP diferente de `POST`.
  - `409 Conflict`: Quórum insuficiente, encadeamento divergente ou bloco adulterado.
- **Corpo da Resposta (`200 OK`):**

```json
{
  "ok": true,
  "msg": "bloco aplicado"
}
```

---

### 3.3. Sincronização e Auditoria da Cadeia Completa
Retorna a lista completa de blocos (`[]Bloco`) armazenada no nó, desde o Bloco Gênesis (`indice: 0`). Utilizada para recuperação automática de nós que retornam após queda e para auditoria independente. Ao receber uma cadeia remota, o receptor executa `ValidarCadeiaCompleta`, rejeitando automaticamente qualquer histórico adulterado.

- **Método e Caminho:** `GET /blockchain/cadeia`
- **Códigos de Retorno:**
  - `200 OK`: Array JSON contendo todos os blocos da cadeia.
  - `405 Method Not Allowed`: Método HTTP diferente de `GET`.

---

### 3.4. Auditoria Independente de Conta e Reputação
Permite que qualquer participante consulte o saldo disponível, o saldo bloqueado (*escrow*), o *nonce* atual e todo o histórico público de reputação vinculado à chave pública de um usuário, consultando qualquer nó ativo da rede.

- **Método e Caminho:** `GET /blockchain/auditoria/conta?pubkey=<PUBKEY_HEX>`
- **Códigos de Retorno:**
  - `200 OK`: Dados consolidados da conta e lista de registros de reputação.
- **Exemplo de Resposta (`200 OK`):**

```json
{
  "conta": {
    "pubkey": "<PUBKEY_HEX>",
    "saldo_disponivel": 2500,
    "saldo_bloqueado": 7500,
    "nonce": 1
  },
  "reputacao": [
    {
      "id": "<TX_ID>",
      "itinerario_id": "ITIN-1765119598",
      "alvo_pubkey": "<PUBKEY_HEX>",
      "autor_pubkey": "<PUBKEY_AUTOR>",
      "tipo": "AVALIACAO",
      "nota": 5,
      "descricao": "pontual",
      "timestamp": 1765123200
    }
  ]
}
```

---

### 3.5. Auditoria Independente de Itinerário
Retorna o ciclo de vida financeiro completo de um itinerário registrado no ledger (trechos, motoristas, valor total, status `CONFIRMADO`/`CONCLUIDO`/`CANCELADO`, valores repassados ou estornados e hashes das transações).

- **Método e Caminho:** `GET /blockchain/auditoria/itinerario?id=<ITINERARIO_ID>`
- **Códigos de Retorno:**
  - `200 OK`: Objeto `ItinerarioLedger` completo.
  - `404 Not Found`: Itinerário inexistente no ledger.
- **Exemplo de Resposta (`200 OK`):**

```json
{
  "itinerario_id": "ITIN-1765119598",
  "passageiro_pubkey": "<PUBKEY_PASSAGEIRO>",
  "data_partida": 1765368000,
  "trechos": [
    {
      "empresa_id": "EMP_A",
      "carona_id": "EMP_A-C1",
      "motorista_pubkey": "<PUBKEY_MOT_A>",
      "origem": "Salvador",
      "destino": "Feira",
      "valor_centavos": 3000
    },
    {
      "empresa_id": "EMP_B",
      "carona_id": "EMP_B-C1",
      "motorista_pubkey": "<PUBKEY_MOT_B>",
      "origem": "Feira",
      "destino": "Conquista",
      "valor_centavos": 6000
    }
  ],
  "valor_total": 9000,
  "status": "CONCLUIDO",
  "valor_repassado": 9000,
  "tx_confirmacao_id": "<TX_ID_ESCROW>",
  "tx_encerramento_id": "<TX_ID_CONCLUIR>"
}
```

---

## 4. Tabela Resumo de Recursos e Códigos HTTP

| Recurso (Endpoint) | Método | Camada | Papel no Protocolo | Sucesso | Erro de Concorrência / Negócio | Erro de Requisição |
| :--- | :---: | :--- | :--- | :---: | :---: | :---: |
| `/consorcio/caronas` | `GET` | Consórcio | Descoberta de Grafo Federado (BFS) | `200 OK` | - | `405 Method Not Allowed` |
| `/consorcio/reservas/preparar` | `POST` | Consórcio | 2PC Fase 1 (*Prepare* + *Lease* 3s + Lamport) | `200 OK` | `409 Conflict` | `400 Bad Request` |
| `/consorcio/reservas/confirmar` | `POST` | Consórcio | 2PC Fase 2 (*Commit* + Persistência) | `200 OK` | `409 Conflict` | `400 Bad Request` |
| `/consorcio/reservas/abortar` | `POST` | Consórcio | 2PC Fase 2 (*Rollback* / Compensação) | `200 OK` | - | `400 Bad Request` |
| `/consorcio/reservas/cancelar` | `POST` | Consórcio | Cancelamento de Assento em Parceiro | `200 OK` | `409 Conflict` | `400 Bad Request` |
| `/blockchain/propor` | `POST` | Blockchain | Consenso PoA Fase 1 (Endosso Ed25519) | `200 OK` | `409 Conflict` | `400 Bad Request` |
| `/blockchain/confirmar` | `POST` | Blockchain | Consenso PoA Fase 2 (Commit de Bloco) | `200 OK` | `409 Conflict` | `400 Bad Request` |
| `/blockchain/cadeia` | `GET` | Blockchain | Sincronização Pós-Queda e Auditoria | `200 OK` | - | `405 Method Not Allowed` |
| `/blockchain/auditoria/conta` | `GET` | Blockchain | Auditoria de Saldo, Escrow e Reputação | `200 OK` | - | - |
| `/blockchain/auditoria/itinerario` | `GET` | Blockchain | Auditoria Financeira de Itinerário | `200 OK` | `404 Not Found` | - |

---

## 5. Diagrama de Sequência: 2PC Multi-Empresa Acoplado ao Escrow na Blockchain

O diagrama abaixo detalha o fluxo completo de busca federada, assinatura na origem, travamento 2PC (Fase 1), selagem do *escrow* via consenso PoA com quórum (2/3) e confirmação definitiva (Fase 2) ou *rollback* atômico:

```mermaid
sequenceDiagram
    autonumber
    actor P as Passageiro (CLI TCP + Ed25519)
    participant A as Servidor Empresa A (Coordenador + Validador)
    participant B as Servidor Empresa B (Participante + Validador)
    participant C as Servidor Empresa C (Participante + Validador)

    P->>A: TCP {"op":"BUSCAR","data":{"origem":"Salvador","destino":"Montes Claros","data":"2026-12-10"}}
    par Consulta Federada Paralela (Timeout = 800ms)
        A->>B: GET /consorcio/caronas?data=2026-12-10
        B-->>A: 200 OK (Caronas EMP_B + MotoristaPubKey, LamportTS)
    and
        A->>C: GET /consorcio/caronas?data=2026-12-10
        C-->>A: 200 OK (Caronas EMP_C + MotoristaPubKey, LamportTS)
    end
    Note over A: Executa BFS Multi-Salto<br/>Monta EMP_A-C1 + EMP_B-C1 + EMP_C-C1
    A-->>P: TCP {"ok":true,"res":[ItinerarioComposto]}

    Note over P: Assina RESERVAR_ESCROW localmente<br/>com chave privada Ed25519 (wallet_*.json)
    P->>A: TCP {"op":"RESERVAR","data":{"caronaid":"...","tx_escrow":{...}}}
    Note over A: Ordenação Canônica Anti-Deadlock<br/>Avança Relógio de Lamport + Gera TxID

    rect rgb(235, 245, 255)
        Note over A,C: Fase 1 do 2PC: Pré-Reserva com Lease (TTL = 3s) e Ordenação de Lamport
        A->>A: PreReservarLocal (EMP_A-C1, TxID, LamportTS) via Canal CSP
        A->>B: POST /consorcio/reservas/preparar (TxID, EMP_B-C1, LamportTS)
        B-->>A: 200 OK {"ok":true, "lamportts":L_B}
        A->>C: POST /consorcio/reservas/preparar (TxID, EMP_C-C1, LamportTS)
        C-->>A: 200 OK {"ok":true, "lamportts":L_C}
    end

    rect rgb(255, 250, 225)
        Note over A,C: Etapa Intermediária: Consenso PoA da Blockchain (RESERVAR_ESCROW)
        A->>A: Cria Bloco Candidato + Assina HashBloco (1/3)
        par Coleta de Endossos Ed25519 (Timeout = 1200ms)
            A->>B: POST /blockchain/propor (Bloco Candidato)
            B-->>A: 200 OK {"ok":true, "assinatura":Sig_B}
        and
            A->>C: POST /blockchain/propor (Bloco Candidato)
            C-->>A: 200 OK {"ok":true, "assinatura":Sig_C}
        end
        Note over A: Quórum Atingido (>= 2/3)<br/>Aplica Bloco + Grava /data/chain_emp_a.json
        par Replicação do Bloco Selado
            A->>B: POST /blockchain/confirmar (Bloco Selado)
            B-->>A: 200 OK (Grava /data/chain_emp_b.json)
        and
            A->>C: POST /blockchain/confirmar (Bloco Selado)
            C-->>A: 200 OK (Grava /data/chain_emp_c.json)
        end
    end

    alt Assentos preparados E Escrow selado na Blockchain
        rect rgb(235, 255, 235)
            Note over A,C: Fase 2 do 2PC: Confirmação Definitiva (COMMIT) + Persistência em Disco
            A->>A: ConfirmarReservaLocal (EMP_A-C1, TxID) + Grava /data/emp_a.json
            A->>B: POST /consorcio/reservas/confirmar (TxID, EMP_B-C1, LamportTS)
            B-->>A: 200 OK {"ok":true} (Grava /data/emp_b.json)
            A->>C: POST /consorcio/reservas/confirmar (TxID, EMP_C-C1, LamportTS)
            C-->>A: 200 OK {"ok":true} (Grava /data/emp_c.json)
            A-->>P: TCP {"ok":true,"msg":"reserva e escrow confirmados"}
        end
    else Recusa no PREPARE, falha de rede OU Escrow rejeitado (saldo/assinatura/nonce)
        rect rgb(255, 235, 235)
            Note over A,C: Fase 2 do 2PC: Aborto Atômico (ABORT) e Liberação Imediata dos Assentos
            A->>A: AbortarReservaLocal (EMP_A-C1, TxID)
            A->>B: POST /consorcio/reservas/abortar (TxID, EMP_B-C1, LamportTS)
            B-->>A: 200 OK {"ok":true}
            A->>C: POST /consorcio/reservas/abortar (TxID, EMP_C-C1, LamportTS)
            C-->>A: 200 OK {"ok":true}
            A-->>P: TCP {"ok":false,"msg":"escrow rejeitado / assento indisponivel"}
        end
    end
```