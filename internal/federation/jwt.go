package federation

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"
	"time"
)

// jwk é uma chave pública do provedor (só RSA e EC; chaves simétricas nunca são aceitas).
type jwk struct {
	kid string
	alg string
	pub crypto.PublicKey
}

type rawJWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func b64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func parseJWK(r rawJWK) (*jwk, error) {
	if r.Use != "" && r.Use != "sig" {
		return nil, errors.New("chave não é de assinatura")
	}
	switch r.Kty {
	case "RSA":
		n, err1 := b64(r.N)
		e, err2 := b64(r.E)
		if err1 != nil || err2 != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 { // RSA de pelo menos 2048 bits
			return nil, errors.New("chave RSA inválida ou curta demais")
		}
		ei := 0
		for _, b := range e {
			ei = ei<<8 | int(b)
		}
		return &jwk{r.Kid, r.Alg, &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: ei}}, nil
	case "EC":
		var c elliptic.Curve
		switch r.Crv {
		case "P-256":
			c = elliptic.P256()
		case "P-384":
			c = elliptic.P384()
		case "P-521":
			c = elliptic.P521()
		default:
			return nil, errors.New("curva não suportada")
		}
		x, err1 := b64(r.X)
		y, err2 := b64(r.Y)
		if err1 != nil || err2 != nil {
			return nil, errors.New("chave EC inválida")
		}
		pk := &ecdsa.PublicKey{Curve: c, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !c.IsOnCurve(pk.X, pk.Y) { //nolint:staticcheck // conferência explícita do ponto
			return nil, errors.New("chave EC fora da curva")
		}
		return &jwk{r.Kid, r.Alg, pk}, nil
	}
	return nil, errors.New("tipo de chave não suportado")
}

// jwks lê as chaves do provedor (com cache; force relê, usado quando aparece um kid novo: rotação de chaves).
func (c *Client) jwks(ctx context.Context, u string, force bool) (map[string]jwk, error) {
	// releitura forçada (kid desconhecido) no máximo a cada 30 s por endereço: um token forjado com kid inventado
	// não faz o Coruja martelar o provedor
	c.mu.Lock()
	v, ok := c.keys[u]
	fresh := ok && c.now().Sub(v.at) < cacheTTL
	if fresh && (!force || c.now().Sub(c.forced[u]) < 30*time.Second) {
		c.mu.Unlock()
		return v.v, nil
	}
	if force {
		if c.forced == nil {
			c.forced = map[string]time.Time{}
		}
		c.forced[u] = c.now()
	}
	c.mu.Unlock()
	var set struct{ Keys []rawJWK }
	if err := c.getJSON(ctx, "chaves", u, &set); err != nil {
		return nil, err
	}
	keys := map[string]jwk{}
	for i, r := range set.Keys {
		k, err := parseJWK(r)
		if err != nil {
			continue
		}
		id := k.kid
		if id == "" {
			id = fmt.Sprintf("#%d", i)
		}
		keys[id] = *k
	}
	if len(keys) == 0 {
		return nil, stepErr("chaves", "o provedor não publicou nenhuma chave de assinatura RSA ou EC utilizável")
	}
	c.mu.Lock()
	if c.keys == nil {
		c.keys = map[string]cached[map[string]jwk]{}
	}
	c.keys[u] = cached[map[string]jwk]{keys, c.now()}
	c.mu.Unlock()
	return keys, nil
}

// algoritmos aceitos: só assinatura assimétrica. "none" e HMAC (HS*) são recusados sempre.
var algHash = map[string]crypto.Hash{
	"RS256": crypto.SHA256, "RS384": crypto.SHA384, "RS512": crypto.SHA512,
	"PS256": crypto.SHA256, "PS384": crypto.SHA384, "PS512": crypto.SHA512,
	"ES256": crypto.SHA256, "ES384": crypto.SHA384, "ES512": crypto.SHA512,
}

func newHash(h crypto.Hash) hash.Hash {
	switch h {
	case crypto.SHA384:
		return sha512.New384()
	case crypto.SHA512:
		return sha512.New()
	}
	return sha256.New()
}

func verifySig(alg string, k jwk, signed, sig []byte) bool {
	h, ok := algHash[alg]
	if !ok {
		return false
	}
	if k.alg != "" && k.alg != alg { // a chave diz com qual algoritmo pode ser usada
		return false
	}
	d := newHash(h)
	d.Write(signed)
	sum := d.Sum(nil)
	switch pub := k.pub.(type) {
	case *rsa.PublicKey:
		switch alg[:2] {
		case "RS":
			return rsa.VerifyPKCS1v15(pub, h, sum, sig) == nil
		case "PS":
			return rsa.VerifyPSS(pub, h, sum, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
	case *ecdsa.PublicKey:
		if alg[:2] != "ES" {
			return false
		}
		size := (pub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return false
		}
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		return ecdsa.Verify(pub, sum, r, s)
	}
	return false
}

const skew = 2 * time.Minute

// Verify confere o ID token: assinatura (chave do provedor), emissor, público (o client ID), validade e nonce.
// Devolve as declarações.
func (c *Client) Verify(ctx context.Context, e *Endpoints, p Provider, token, nonce string) (map[string]any, error) {
	return c.verify(ctx, e, p, token, nonce, true)
}

// verify é o Verify com o nonce opcional: o login com senha (sem navegador) não tem nonce; o token vem direto do
// endpoint de token, pela conexão TLS que o próprio Coruja abriu.
func (c *Client) verify(ctx context.Context, e *Endpoints, p Provider, token, nonce string, checkNonce bool) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, stepErr("token", "o ID token não é um JWT válido")
	}
	hb, err1 := b64(parts[0])
	pb, err2 := b64(parts[1])
	sig, err3 := b64(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, stepErr("token", "o ID token não é um JWT válido")
	}
	var head struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if json.Unmarshal(hb, &head) != nil {
		return nil, stepErr("token", "cabeçalho do ID token inválido")
	}
	if _, ok := algHash[head.Alg]; !ok {
		return nil, stepErr("token", "o ID token usa o algoritmo %q, que o Coruja não aceita (use RS256, PS256 ou ES256)", head.Alg)
	}
	signed := []byte(parts[0] + "." + parts[1])
	ok := false
	for attempt := 0; attempt < 2 && !ok; attempt++ {
		keys, err := c.jwks(ctx, e.JWKS, attempt == 1)
		if err != nil {
			return nil, err
		}
		if head.Kid != "" {
			if k, found := keys[head.Kid]; found {
				ok = verifySig(head.Alg, k, signed, sig)
				break // kid conhecido: o resultado vale (não tenta as outras chaves)
			}
			continue // kid novo: o provedor trocou as chaves; relê uma vez
		}
		for _, k := range keys {
			if verifySig(head.Alg, k, signed, sig) {
				ok = true
				break
			}
		}
	}
	if !ok {
		return nil, stepErr("token", "a assinatura do ID token não confere com as chaves do provedor")
	}
	var claims map[string]any
	dec := json.NewDecoder(strings.NewReader(string(pb)))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil {
		return nil, stepErr("token", "declarações do ID token inválidas")
	}
	claims = normNumbers(claims).(map[string]any)
	if iss := str(claims["iss"]); iss != e.Issuer {
		return nil, stepErr("token", "o ID token veio de outro emissor (%q, esperado %q)", iss, e.Issuer)
	}
	aud := strs(claims["aud"])
	if !hasStr(aud, p.ClientID) {
		return nil, stepErr("token", "o ID token foi emitido para outro cliente (público %v)", aud)
	}
	if len(aud) > 1 {
		if azp := str(claims["azp"]); azp != "" && azp != p.ClientID {
			return nil, stepErr("token", "o ID token foi emitido para outro cliente (azp %q)", azp)
		}
	}
	now := c.now()
	exp, okExp := claims["exp"].(float64)
	if !okExp || now.After(time.Unix(int64(exp), 0).Add(skew)) {
		return nil, stepErr("token", "o ID token expirou (confira o relógio do servidor)")
	}
	if nbf, ok := claims["nbf"].(float64); ok && now.Add(skew).Before(time.Unix(int64(nbf), 0)) {
		return nil, stepErr("token", "o ID token ainda não vale (confira o relógio do servidor)")
	}
	if iat, ok := claims["iat"].(float64); ok && now.Add(skew).Before(time.Unix(int64(iat), 0)) {
		return nil, stepErr("token", "o ID token foi emitido no futuro (confira o relógio do servidor)")
	}
	if n := str(claims["nonce"]); checkNonce && (subtle.ConstantTimeCompare([]byte(n), []byte(nonce)) != 1 || nonce == "") {
		return nil, stepErr("token", "o nonce do ID token não confere (tentativa repetida ou login de outra janela)")
	}
	if str(claims["sub"]) == "" {
		return nil, stepErr("token", "o ID token não traz o identificador do usuário (sub)")
	}
	return claims, nil
}

// normNumbers troca json.Number por float64 (números grandes de grupos continuam texto pelo str()).
func normNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normNumbers(e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = normNumbers(e)
		}
		return x
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	}
	return v
}
