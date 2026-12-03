// Package fedtest é um provedor OpenID Connect falso para os testes: descoberta, chaves (RSA e EC), token (com PKCE e
// credenciais do cliente), userinfo e um "login" que faz o papel do navegador na tela do provedor.
package fedtest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type IdP struct {
	Srv *httptest.Server

	Mu       sync.Mutex
	RSA      *rsa.PrivateKey
	EC       *ecdsa.PrivateKey
	Kid      string
	Alg      string         // RS256 | PS256 | ES256 | HS256 | none
	Claims   map[string]any // declarações do próximo login (somadas às padrão; sobrescrevem)
	UserInfo map[string]any
	ClientID string
	Secret   string
	Basic    bool // exige client_secret_basic
	// login com senha (grant_type=password): Users = login → senha; NoPassword = cliente sem o fluxo liberado;
	// MFA = exige MFA (como o Entra ID); LastLogin = o último login recebido
	Users      map[string]string
	NoPassword bool
	MFA        bool
	LastLogin  string

	codes map[string]code
}

type code struct{ challenge, nonce, redirect string }

func New(t testing.TB) *IdP {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f := &IdP{RSA: k, EC: ek, Kid: "k1", Alg: "RS256", ClientID: "coruja", Secret: "segredo", codes: map[string]code{}}
	mux := http.NewServeMux()
	f.Srv = httptest.NewServer(mux)
	t.Cleanup(f.Srv.Close)
	iss := f.Issuer()
	mux.HandleFunc("/realms/x/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": iss, "authorization_endpoint": iss + "/auth", "token_endpoint": iss + "/token", "userinfo_endpoint": iss + "/userinfo", "jwks_uri": iss + "/certs"})
	})
	mux.HandleFunc("/realms/x/certs", func(w http.ResponseWriter, r *http.Request) {
		f.Mu.Lock()
		defer f.Mu.Unlock()
		enc := base64.RawURLEncoding.EncodeToString
		e := big.NewInt(int64(f.RSA.E)).Bytes()
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{
			map[string]any{"kty": "RSA", "kid": f.Kid, "use": "sig", "n": enc(f.RSA.N.Bytes()), "e": enc(e)},
			map[string]any{"kty": "EC", "kid": "ec1", "crv": "P-256", "x": enc(f.EC.X.FillBytes(make([]byte, 32))), "y": enc(f.EC.Y.FillBytes(make([]byte, 32)))},
			map[string]any{"kty": "oct", "kid": "hs", "k": enc([]byte("segredo-simetrico"))},
		}})
	})
	mux.HandleFunc("/realms/x/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer acesso" {
			w.WriteHeader(401)
			return
		}
		f.Mu.Lock()
		defer f.Mu.Unlock()
		json.NewEncoder(w).Encode(f.UserInfo)
	})
	mux.HandleFunc("/realms/x/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		id, sec, isBasic := r.BasicAuth()
		if !isBasic {
			id, sec = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		f.Mu.Lock()
		defer f.Mu.Unlock()
		if id != f.ClientID || sec != f.Secret || (f.Basic && !isBasic) {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client", "error_description": "Invalid client credentials"})
			return
		}
		if r.Form.Get("grant_type") == "password" {
			u := strings.ToLower(r.Form.Get("username")) // AD FS, Entra e Keycloak não diferenciam maiúsculas
			f.LastLogin = u
			switch {
			case f.NoPassword:
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized_client", "error_description": "Client not allowed for direct access grants"})
			case f.Users[u] == "" || f.Users[u] != r.Form.Get("password"):
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "Invalid user credentials"})
			case f.MFA:
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "AADSTS50076: Due to a configuration change made by your administrator, you must use multi-factor authentication"})
			case !strings.Contains(r.Form.Get("scope"), "openid"):
				json.NewEncoder(w).Encode(map[string]string{"access_token": "acesso", "token_type": "Bearer"})
			default:
				c := map[string]any{"iss": iss, "aud": f.ClientID, "sub": "u-" + u, "exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(),
					"preferred_username": u, "given_name": "Maria", "family_name": "Silva"}
				for k, v := range f.Claims {
					c[k] = v
				}
				json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(c), "access_token": "acesso", "token_type": "Bearer"})
			}
			return
		}
		ci, ok := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != ci.challenge || r.Form.Get("redirect_uri") != ci.redirect {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "Code not valid"})
			return
		}
		c := map[string]any{"iss": iss, "aud": f.ClientID, "sub": "u-123", "exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": ci.nonce,
			"preferred_username": "maria", "given_name": "Maria", "family_name": "Silva"}
		for k, v := range f.Claims {
			c[k] = v
		}
		json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(c), "access_token": "acesso", "token_type": "Bearer"})
	})
	return f
}

func (f *IdP) Issuer() string { return f.Srv.URL + "/realms/x" }

func (f *IdP) sign(c map[string]any) string {
	enc := base64.RawURLEncoding.EncodeToString
	kid := f.Kid
	if f.Alg == "ES256" {
		kid = "ec1"
	}
	h, _ := json.Marshal(map[string]string{"alg": f.Alg, "kid": kid, "typ": "JWT"})
	p, _ := json.Marshal(c)
	in := enc(h) + "." + enc(p)
	sum := sha256.Sum256([]byte(in))
	var sig []byte
	switch f.Alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, f.RSA, crypto.SHA256, sum[:])
	case "PS256":
		sig, _ = rsa.SignPSS(rand.Reader, f.RSA, crypto.SHA256, sum[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, f.EC, sum[:])
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case "HS256":
		m := hmac.New(sha256.New, []byte("segredo-simetrico"))
		m.Write([]byte(in))
		sig = m.Sum(nil)
	case "none":
		return in + "."
	}
	return in + "." + enc(sig)
}

// Login faz o papel da pessoa na tela do provedor: confere a URL de autorização e devolve o código e o state com que o
// provedor mandaria o navegador de volta (redirect_uri?code=...&state=...).
func (f *IdP) Login(t testing.TB, authURL string) (callback string, codeV string, state string) {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || !strings.Contains(q.Get("scope"), "openid") ||
		q.Get("client_id") != f.ClientID || q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatalf("URL de autorização incompleta: %s", authURL)
	}
	codeV = "c" + q.Get("state")
	f.Mu.Lock()
	f.codes[codeV] = code{q.Get("code_challenge"), q.Get("nonce"), q.Get("redirect_uri")}
	f.Mu.Unlock()
	return q.Get("redirect_uri") + "?" + url.Values{"code": {codeV}, "state": {q.Get("state")}}.Encode(), codeV, q.Get("state")
}
