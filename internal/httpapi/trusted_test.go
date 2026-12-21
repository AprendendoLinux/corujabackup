package httpapi

import (
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/auth"
)

// Dispositivo confiável do 2FA (0.0.89): marcado, o mesmo navegador não pede o código por 30 dias; outro navegador
// pede; trocar a senha ou esquecer os dispositivos volta a pedir.
func TestDoisFatoresDispositivoConfiavel(t *testing.T) {
	e := newEnv(t)
	c := setupAdmin(e)
	secret := c.mustOK("POST", "/api/me/2fa/begin", nil)["secret"].(string)
	code, _ := auth.TOTPCode(secret, e.now)
	c.mustOK("POST", "/api/me/2fa/enable", map[string]string{"code": code})

	step := func() string { e.now = e.now.Add(2 * time.Minute); k, _ := auth.TOTPCode(secret, e.now); return k }
	login := func(b *client) bool {
		_, m := b.do("POST", "/api/login", map[string]string{"username": "admin", "password": pw})
		return m["needs_2fa"] == true
	}
	// sem marcar: o próximo login no mesmo navegador pede de novo
	b := e.client()
	if !login(b) {
		t.Fatal("pede o 2FA")
	}
	b.mustOK("POST", "/api/login/2fa", map[string]any{"code": step()})
	b.mustOK("POST", "/api/logout", nil)
	if !login(b) {
		t.Fatal("sem confiar, pede de novo")
	}
	// marcando "confiar": o próximo login nesse navegador entra direto
	b.mustOK("POST", "/api/login/2fa", map[string]any{"code": step(), "trust": true})
	if m := b.mustOK("GET", "/api/me/trusted-devices", nil); m["count"] != float64(1) || m["this_browser"] != true || m["days"] != float64(30) {
		t.Fatalf("dispositivos: %v", m)
	}
	b.mustOK("POST", "/api/logout", nil)
	if login(b) {
		t.Fatal("dispositivo confiável não pede o 2FA")
	}
	if code, _ := b.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("entrou: %d", code)
	}
	// a senha continua sendo pedida
	o := e.client()
	if code, _ := o.do("POST", "/api/login", map[string]string{"username": "admin", "password": "errada-errada"}); code != 401 {
		t.Fatalf("senha errada: %d", code)
	}
	// outro navegador pede
	if !login(e.client()) {
		t.Fatal("outro navegador pede o 2FA")
	}
	// depois de 30 dias, pede de novo
	e.now = e.now.Add(31 * 24 * time.Hour)
	e.api.Store.DB.Exec("UPDATE trusted_devices SET expires_at = UTC_TIMESTAMP() - INTERVAL 1 MINUTE")
	b.mustOK("POST", "/api/logout", nil)
	if !login(b) {
		t.Fatal("vencido, pede o 2FA")
	}
	b.mustOK("POST", "/api/login/2fa", map[string]any{"code": step(), "trust": true})
	// esquecer os dispositivos: pede de novo
	b.mustOK("DELETE", "/api/me/trusted-devices", nil)
	b.mustOK("POST", "/api/logout", nil)
	if !login(b) {
		t.Fatal("esquecidos, pede o 2FA")
	}
	b.mustOK("POST", "/api/login/2fa", map[string]any{"code": step(), "trust": true})
	// trocar a senha esquece todos
	b.mustOK("POST", "/api/me/password", map[string]string{"current": pw, "new": pw + "-nova"})
	b.mustOK("POST", "/api/logout", nil)
	_, m := b.do("POST", "/api/login", map[string]string{"username": "admin", "password": pw + "-nova"})
	if m["needs_2fa"] != true {
		t.Fatalf("senha nova: os dispositivos confiáveis deixam de valer: %v", m)
	}
	// e nada sobra no banco
	var n int
	e.api.Store.DB.QueryRow("SELECT COUNT(*) FROM trusted_devices").Scan(&n)
	if n != 0 {
		t.Fatalf("sobrou dispositivo: %d", n)
	}
}
