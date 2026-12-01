package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
)

// Página Sistema: o endereço de retorno do login das nuvens é configuração (nasce com o do projeto), vale na hora ao
// salvar, aceita só o endereço do site, pode ser testado antes e só administradores mexem.
func TestSistemaEnderecoDeRetorno(t *testing.T) {
	old := cloud.BrokerURL()
	defer cloud.SetBrokerURL(old)
	e := newEnv(t)
	adm := setupAdmin(e)
	if m := adm.mustOK("GET", "/api/system/settings", nil); m["oauth_broker_url"] != "https://corujabackup.com.br" {
		t.Fatalf("a instalação nasce com o endereço do projeto: %v", m)
	}
	for _, bad := range []string{"corujabackup.com.br", "ftp://x.com", "https://x.com/oauth", "https://x.com/?a=1", "https://user@x.com"} {
		if code, _ := adm.do("PUT", "/api/system/settings", map[string]any{"oauth_broker_url": bad}); code != 400 {
			t.Errorf("%q deveria ser recusado: %d", bad, code)
		}
	}
	adm.mustOK("PUT", "/api/system/settings", map[string]any{"oauth_broker_url": " https://login.exemplo.com.br/ ", "base_url": "https://painel.exemplo.com.br/"})
	if cloud.BrokerURL() != "https://login.exemplo.com.br" || cloud.BrokerRedirect(cloud.TypeDropbox) != "https://login.exemplo.com.br/oauth/dropbox/callback" {
		t.Fatalf("o endereço salvo vale na hora: %q", cloud.BrokerURL())
	}
	if m := adm.mustOK("GET", "/api/system/settings", nil); m["oauth_broker_url"] != "https://login.exemplo.com.br" || m["base_url"] != "https://painel.exemplo.com.br" {
		t.Fatalf("configuração gravada: %v", m)
	}
	if d := adm.mustOK("GET", "/api/clouds", nil)["defaults"].(map[string]any); d["broker"] != "https://login.exemplo.com.br" || d["dropbox_web"] != true {
		t.Fatalf("a tela de storages usa o endereço novo: %v", d)
	}
	// vazio desliga o login pelo botão
	adm.mustOK("PUT", "/api/system/settings", map[string]any{"oauth_broker_url": ""})
	if d := adm.mustOK("GET", "/api/clouds", nil)["defaults"].(map[string]any); d["dropbox_web"] != false || d["onedrive_web"] != false {
		t.Fatalf("sem endereço, sem login pelo botão: %v", d)
	}

	// teste do endereço: as três páginas de retorno precisam ser as do Coruja
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/oauth/") && strings.HasSuffix(r.URL.Path, "/callback") {
			w.Write([]byte(`<html><script src="/oauth-callback.js"></script></html>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer good.Close()
	if m := adm.mustOK("POST", "/api/system/oauth-broker/test", map[string]any{"url": good.URL}); m["ok"] != true {
		t.Fatalf("endereço certo: %v", m)
	}
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("outro site")) }))
	defer wrong.Close()
	if m := adm.mustOK("POST", "/api/system/oauth-broker/test", map[string]any{"url": wrong.URL}); m["ok"] != false || !strings.Contains(m["detail"].(string), "não é a de retorno") {
		t.Fatalf("site que não é o do Coruja: %v", m)
	}

	// só administradores
	adm.mustOK("POST", "/api/users", map[string]string{"username": "oper-sis", "password": pw, "role": "operator"})
	op := e.client()
	op.mustOK("POST", "/api/login", map[string]string{"username": "oper-sis", "password": pw})
	if code, _ := op.do("PUT", "/api/system/settings", map[string]any{"oauth_broker_url": "https://x.com"}); code != 403 {
		t.Fatalf("operador não muda o sistema: %d", code)
	}
}
