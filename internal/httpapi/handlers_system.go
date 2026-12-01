package httpapi

// Página Sistema (Administração): endereços que antes ficavam no código ou espalhados pelas telas. O endereço de retorno do
// login das nuvens por popup (Google Drive, OneDrive, Dropbox) e o endereço público do sistema (links nos e-mails).

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
)

const (
	keyBroker  = "oauth.broker_url"
	keyBaseURL = "app.base_url"
)

func (s *Server) getSystem(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	m, err := s.Store.GetSettings(r.Context(), keyBroker, keyBaseURL)
	if err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	writeJSON(w, 200, map[string]string{"oauth_broker_url": m[keyBroker], "base_url": m[keyBaseURL]})
}

// cleanOrigin confere um endereço "http(s)://host[:porta]" (sem caminho, consulta ou fragmento) e o devolve sem "/" no fim.
// O retorno do login é comparado com a origem da janela que o recebe: um caminho depois do domínio não funcionaria.
func cleanOrigin(raw string) (string, string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(raw) > 255 {
		return "", "endereço inválido: use https://seu-dominio"
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "use só o endereço do site, sem caminho depois do domínio (ex.: https://corujabackup.com.br)"
	}
	return u.Scheme + "://" + u.Host, ""
}

func (s *Server) saveSystem(w http.ResponseWriter, r *http.Request, cu *ctxUser) {
	var in struct {
		Broker  string `json:"oauth_broker_url"`
		BaseURL string `json:"base_url"`
	}
	if !decode(w, r, &in) {
		return
	}
	broker, msg := cleanOrigin(in.Broker)
	if msg != "" {
		writeErr(w, 400, "endereço de retorno do login: "+msg)
		return
	}
	base := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(base) > 255 {
			writeErr(w, 400, "endereço público do sistema inválido: use http:// ou https://")
			return
		}
	}
	if err := s.Store.SetSetting(r.Context(), keyBroker, broker); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	if err := s.Store.SetSetting(r.Context(), keyBaseURL, base); err != nil {
		writeErr(w, 500, "erro interno")
		return
	}
	cloud.SetBrokerURL(broker) // vale já no próximo login
	s.Store.Audit(r.Context(), cu.User.ID, cu.User.Username, "system.settings", "retorno do login: "+orNone(broker)+" · endereço público: "+orNone(base), s.clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "oauth_broker_url": broker, "base_url": base})
}

func orNone(s string) string {
	if s == "" {
		return "(vazio)"
	}
	return s
}

// testBroker confere se o endereço serve as páginas de retorno do login (as três: Google, Microsoft e Dropbox), antes de
// salvar: um endereço errado só apareceria quando alguém tentasse conectar uma nuvem.
func (s *Server) testBroker(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	var in struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &in) {
		return
	}
	origin, msg := cleanOrigin(in.URL)
	if msg == "" && origin == "" {
		msg = "informe o endereço"
	}
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var problems []string
	for _, p := range []string{"google", "microsoft", "dropbox"} {
		page := origin + "/oauth/" + p + "/callback"
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
		resp, err := client.Do(req)
		if err != nil {
			problems = append(problems, page+": sem resposta ("+shortNetErr(err)+")")
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch {
		case resp.StatusCode != 200:
			problems = append(problems, page+": respondeu "+resp.Status)
		case !strings.Contains(string(body), "oauth-callback.js"):
			problems = append(problems, page+": a página não é a de retorno do login do Coruja Backup")
		}
	}
	if len(problems) > 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "detail": strings.Join(problems, "; ")})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "detail": "as páginas de retorno do Google, da Microsoft e do Dropbox respondem em " + origin})
}

func shortNetErr(err error) string {
	m := err.Error()
	if i := strings.LastIndex(m, ": "); i >= 0 {
		m = m[i+2:]
	}
	return m
}
