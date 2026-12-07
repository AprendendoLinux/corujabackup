package federation

import "testing"

func TestNomeEEmailDasDeclaracoes(t *testing.T) {
	adfs := Provider{Kind: KindADFS, UsernameClaim: "upn"}
	cases := []struct {
		name               string
		claims             map[string]any
		email, first, last string
		display            string
	}{
		{"UPN de domínio interno não vira e-mail", map[string]any{"upn": "henrique.fagundes@clubenaval.intra"}, "", "", "", ""},
		{"UPN de domínio de verdade vira e-mail", map[string]any{"upn": "maria@empresa.com.br"}, "maria@empresa.com.br", "", "", ""},
		{"e-mail da declaração vence o UPN", map[string]any{"upn": "henrique@clubenaval.intra", "email": "Henrique@ClubeNaval.org.br"}, "henrique@clubenaval.org.br", "", "", ""},
		{"nome e sobrenome", map[string]any{"upn": "a@x.intra", "given_name": "Henrique", "family_name": "Fagundes"}, "", "Henrique", "Fagundes", ""},
		{"nome completo", map[string]any{"upn": "a@x.local", "name": "Henrique Fagundes"}, "", "", "", "Henrique Fagundes"},
		{"Display-Name → Name do AD FS", map[string]any{"upn": "a@x.local", "unique_name": "Henrique Fagundes"}, "", "", "", "Henrique Fagundes"},
		{"unique_name que é login não é nome", map[string]any{"upn": "a@x.local", "unique_name": "CLUBENAVAL\\henrique"}, "", "", "", ""},
	}
	for _, c := range cases {
		id := identity(adfs, c.claims)
		if id.Email != c.email || id.FirstName != c.first || id.LastName != c.last || id.DisplayName != c.display {
			t.Errorf("%s: %+v", c.name, id)
		}
	}
	for addr, want := range map[string]bool{"a@clubenaval.intra": true, "a@empresa.local": true, "a@CORP": true, "a@empresa.com.br": false, "a@clubenaval.org.br": false} {
		if InternalDomain(addr) != want {
			t.Errorf("InternalDomain(%q) = %v", addr, !want)
		}
	}
}
