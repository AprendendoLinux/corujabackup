package diagnose

import (
	"strings"
	"testing"
)

func TestHint(t *testing.T) {
	cases := []struct{ err, want string }{
		{"banco _XXX_sisgau_copia_limpo: dump incompleto (código 2, sem marcador final): mysqldump: Couldn't execute 'show create table `v_obras`': Unknown database 'sisgau' (1049)", "A view “v_obras” aponta para o banco “sisgau”"},
		{"TESTE DE RESTAURAÇÃO FALHOU: falha ao restaurar CNMedical: código 1: ERROR 1146 (42S02) at line 824: Table 'cadsocio_cn_PD.Socio_Titular' doesn't exist", "depende da tabela “Socio_Titular” do banco “cadsocio_cn_PD”"},
		{"falha ao restaurar npm: código 1: ERROR 3546 (HY000) at line 24: @@GLOBAL.GTID_PURGED cannot be changed", "GTID"},
		{"open /home/bkp/x.tar.gz: no space left on device", "O disco encheu"},
		{"o backup local foi concluído e conferido, mas o envio para a nuvem falhou: sem espaço na nuvem: livre 43886610922 bytes, o arquivo precisa de 52093976221", "A conta de nuvem não tem espaço"},
		{"", ""},
		{"algo totalmente desconhecido", ""},
	}
	for _, c := range cases {
		got := Hint(c.err)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("Hint(%q) = %q; queria conter %q", c.err, got, c.want)
		}
	}
	// etapas: uma dica por motivo, sem repetir
	multi := "2 etapa(s) com falha — prod: banco a: (1045) Access denied for user ‖ dev: banco b: Access denied for user | banco c: no space left on device"
	h := Hint(multi)
	if strings.Count(h, "recusou o usuário") != 1 || !strings.Contains(h, "O disco encheu") {
		t.Errorf("dica das etapas: %q", h)
	}
}
