//partte especifica para gerar chave aleatoria para os usuarios, vai facilitar no momento dos testes

package cripto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// encapsula um par de chaves Ed25519 em formato hexadecimal para um JSON
type ParChaves struct {
	PubKeyHex  string `json:"pubkey_hex"`
	PrivKeyHex string `json:"privkey_hex"`
}

// cria um novo par Ed25519 criptograficamente seguro
func GerarParChaves() (ParChaves, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return ParChaves{}, err
	}
	return ParChaves{
		PubKeyHex:  hex.EncodeToString(pub),
		PrivKeyHex: hex.EncodeToString(priv),
	}, nil
}

// derivar um par Ed25519 a partir de uma semente textual
// serve para inicializar validadores conhecidos no bloco Genesis e em testes automatizados
func GerarParChavesDeterministico(semente string) ParChaves {
	hashSeed := sha256.Sum256([]byte(semente))
	priv := ed25519.NewKeyFromSeed(hashSeed[:])
	pub := priv.Public().(ed25519.PublicKey)
	return ParChaves{
		PubKeyHex:  hex.EncodeToString(pub),
		PrivKeyHex: hex.EncodeToString(priv),
	}
}

// assina os dados com a chave privada em hexadecimal e retorna a assinatura em hexadecimal
func Assinar(privKeyHex string, dados []byte) (string, error) {
	privBytes, err := hex.DecodeString(privKeyHex)
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		return "", errors.New("chave privada Ed25519 invalida")
	}
	sig := ed25519.Sign(ed25519.PrivateKey(privBytes), dados)
	return hex.EncodeToString(sig), nil
}

// valida uma assinatura Ed25519 em hexadecimal contra a chave publica e os dados originais
func Verificar(pubKeyHex string, dados []byte, assinaturaHex string) bool {
	pubBytes, err := hex.DecodeString(pubKeyHex)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return false
	}
	sigBytes, err := hex.DecodeString(assinaturaHex)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pubBytes), dados, sigBytes)
}

// calcula o digest SHA-256 em hexadecimal
func HashSHA256Hex(dados []byte) string {
	h := sha256.Sum256(dados)
	return hex.EncodeToString(h[:])
}

// Ler a carteira Ed25519 do disco ou gera e persiste uma nova para o email
func CarregarOuCriarCarteira(identificador string) (ParChaves, string, error) {
	limpo := strings.NewReplacer("@", "_", ".", "_", "/", "_", "\\", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(identificador)))
	if limpo == "" {
		limpo = "usuario"
	}
	caminho := "wallet_" + limpo + ".json"

	if raw, err := os.ReadFile(caminho); err == nil {
		var par ParChaves
		if json.Unmarshal(raw, &par) == nil && par.PubKeyHex != "" && par.PrivKeyHex != "" {
			return par, caminho, nil
		}
	}

	par, err := GerarParChaves()
	if err != nil {
		return ParChaves{}, "", err
	}
	raw, err := json.MarshalIndent(par, "", "  ")
	if err != nil {
		return ParChaves{}, "", err
	}
	if err := os.WriteFile(caminho, raw, 0600); err != nil {
		return ParChaves{}, "", err
	}
	return par, caminho, nil
}
