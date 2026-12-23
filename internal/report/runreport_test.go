package report

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// as linhas como o agente grava (dbdump, dbjob, archive, core e mikrotikjob)
var dbLog = []LogLine{
	{"info", `iniciando o job "srv - mysql" (schedule)`},
	{"info", "motor: mysql · origem: contêiner mysql-prod-5.7.44"},
	{"info", "versão do servidor: 5.7.44-log · 4 banco(s): app, app_copia, vazio, quebrado"},
	{"info", "banco app: 7.4 GiB, 293 tabela(s)/coleção(ões), conferido"},
	{"info", "banco app_copia: 3.4 MiB, 25 tabela(s)/coleção(ões), conferido"},
	{"info", "banco vazio: 1.4 KiB, 0 tabela(s)/coleção(ões), conferido"},
	{"error", "banco quebrado: NÃO FOI SALVO: mysqldump: código 2"},
	{"info", "teste de restauração real: restaurando num servidor descartável"},
	{"warn", "teste de restauração: app_copia não restaurou agora (falha ao restaurar: código 1: ERROR 1146); tento de novo depois dos outros (pode depender de outro banco)"},
	{"info", "teste de restauração: app restaurado com 293 tabela(s)/coleção(ões) (igual à origem)"},
	{"error", "teste de restauração: vazio: restaurado com 0 tabela(s)/coleção(ões), a origem tinha 2"},
	{"info", "teste de restauração: app_copia restaurado na nova tentativa, com 25 tabela(s)/coleção(ões) (igual à origem): dependia de outro banco"},
	{"info", "arquivo gerado: srv_mysql_2026-12-11_01h-21m-20s.tar.gz (3.3 GiB, 3 bancos/arquivos)"},
	{"info", "verificação ok: SHA-256 conferido e 4 itens legíveis"},
	{"info", "storage: Coruja Backup/srv/srv_mysql.tar.gz (verificado por sha256)"},
}

func TestLeituraDoLogDeBancos(t *testing.T) {
	d := ParseLog(dbLog)
	if d.EngineLabel() != "MySQL 5.7.44" || d.RestoreMode != "full" || d.Integrity == "" || d.StorageVerified != "sha256" {
		t.Fatalf("cabeçalho: %+v", d)
	}
	if len(d.DBs) != 4 {
		t.Fatalf("esperava 4 bancos: %+v", d.DBs)
	}
	want := map[string][2]string{"app": {"true", "ok"}, "app_copia": {"true", "retry"}, "vazio": {"true", "failed"}, "quebrado": {"false", ""}}
	for _, x := range d.DBs {
		w := want[x.Name]
		if (x.Saved && w[0] != "true") || (!x.Saved && w[0] != "false") || x.Restore != w[1] {
			t.Fatalf("banco %s: %+v", x.Name, x)
		}
	}
	if d.DBs[0].Bytes != parseSize("7.4 GiB") || d.DBs[0].Bytes < 7<<30 || d.DBs[0].Tables != 293 {
		t.Fatalf("tamanho/tabelas: %+v", d.DBs[0])
	}
	saved, total, tested, ok := d.DBCounts()
	if saved != 3 || total != 4 || tested != 3 || ok != 2 {
		t.Fatalf("contagem: %d %d %d %d", saved, total, tested, ok)
	}
}

func TestLeituraDoLogDeArquivosEMikroTik(t *testing.T) {
	f := ParseLog([]LogLine{{"info", "compactando /etc"}, {"info", "compactando /srv/dados"}, {"info", "incremental sobre 2026-12-10: 12 arquivo(s) novo(s) ou alterado(s), 900 sem mudança, 0 apagado(s) desde o anterior"}})
	if strings.Join(f.Paths, ",") != "/etc,/srv/dados" || !strings.HasPrefix(f.Incremental, "12 arquivo") {
		t.Fatalf("arquivos: %+v", f)
	}
	m := ParseLog([]LogLine{
		{"info", "roteador Sede: RouterOS 7.25.2, RB3011UiAS"},
		{"info", "export da configuração: config.rsc (20.7 KiB)"},
		{"info", "export com dados sensíveis: config-com-dados-sensiveis.rsc (20.8 KiB; contém senhas e chaves)"},
		{"info", "backup binário: sede.backup (70.5 KiB, cifrado com a senha do job; apagado do roteador)"},
	})
	if m.RouterName != "Sede" || m.RouterOS != "7.25.2" || len(m.RouterFiles) != 3 || !m.RouterFiles[1].Sensitive || m.RouterFiles[2].Size != "70.5 KiB" {
		t.Fatalf("mikrotik: %+v", m)
	}
}

func groupEvent() RunEvent {
	loc, _ := time.LoadLocation("America/Sao_Paulo")
	st := time.Date(2026, 12, 10, 21, 0, 10, 0, loc)
	at := func(m int) *time.Time { x := st.Add(time.Duration(m) * time.Minute); return &x }
	files := ParseLog([]LogLine{{"info", "compactando /etc"}, {"info", "verificação ok: SHA-256 conferido e 10 itens legíveis"}})
	db := ParseLog(dbLog)
	steps := []RunRow{
		{ID: 50, Job: "srv - Arquivos", Agent: "srv", Kind: "files", Status: "ok", StartedAt: at(0), FinishedAt: at(260), BytesOut: 190 << 30, BytesSource: 200 << 30, Files: 471281, CloudStatus: "ok", VerifiedBy: "sha256", Dest: "nas › /backup", Detail: &files},
		{ID: 51, Job: "srv - mysql", Agent: "srv", Kind: "database", Status: "warning", StartedAt: at(260), FinishedAt: at(290), BytesOut: 3 << 30, Files: 3, CloudStatus: "ok", VerifiedBy: "sha256", Dest: "nas › /backup", Detail: &db,
			Error: "1 de 4 banco(s) NÃO foram salvos <x>"},
	}
	run := RunRow{ID: 49, Job: "srv", Agent: "srv", Kind: "group", Status: "warning", StartedAt: at(0), FinishedAt: at(290), BytesOut: 193 << 30, Files: 471284, Steps: steps,
		LogTail: []string{"21:00:10 linha de log que não pode aparecer"}}
	hist := []RunRow{{ID: 8, Job: "srv", Status: "failed", StartedAt: at(-2880), BytesOut: 100 << 30}, {ID: 28, Job: "srv", Status: "ok", StartedAt: at(-1440), BytesOut: 180 << 30}, run}
	return RunEvent{Brand: DefaultBrand(), Loc: loc, Run: run, History: hist, AttachPDF: true, AttachLog: true}
}

func TestRelatorioDaExecucaoParaOClienteFinal(t *testing.T) {
	e := groupEvent()
	h := e.HTML()
	for _, s := range []string{"Backup concluído, com avisos", "Arquivos", "mysql", "app_copia", "quebrado", "não salvo", "MySQL 5.7.44", "/etc",
		"cid:linha-do-tempo", "cid:historico-job", "Teste de restauração real: 2 de 3 bancos", "&lt;x&gt;", "arquivo .log", "Quinta-feira, 10/12/2026, das 21:00 às 01:50 do dia 11/12"} {
		if !strings.Contains(h, s) {
			t.Fatalf("o e-mail deveria conter %q", s)
		}
	}
	if strings.Contains(h, "linha de log que não pode aparecer") || strings.Contains(h, "<pre") {
		t.Fatal("o corpo do e-mail não leva log")
	}
	if len(e.Images()) != 2 {
		t.Fatalf("gráficos: %d", len(e.Images()))
	}
	for _, im := range e.Images() {
		if !bytes.HasPrefix(im.Data, []byte("\x89PNG")) {
			t.Fatalf("%s não é PNG", im.CID)
		}
	}
	pdf, err := e.PDF()
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatal(err)
	}
	if txt := e.Text(); !strings.Contains(txt, "app_copia") || !strings.Contains(txt, "Etapas:") || strings.Contains(txt, "linha de log") {
		t.Fatalf("texto puro:\n%s", txt)
	}
	// execução simples, sem etapas nem histórico: sem gráficos
	one := RunEvent{Brand: DefaultBrand(), Run: e.Run.Steps[0]}
	if len(one.Images()) != 0 || !strings.Contains(one.HTML(), "Integridade conferida") {
		t.Fatal("execução simples")
	}
	if _, err := one.PDF(); err != nil {
		t.Fatal(err)
	}
}

// O tempo do teste de restauração acabou (0.0.96): os bancos que ficaram de fora contam como não testados.
func TestParseLogTempoDoTesteEsgotado(t *testing.T) {
	d := ParseLog([]LogLine{
		{"info", "banco A: 1.0 MiB, 3 tabela(s)/coleção(ões), conferido"},
		{"info", "banco B: 1.0 MiB, 3 tabela(s)/coleção(ões), conferido"},
		{"info", "banco C: 1.0 MiB, 3 tabela(s)/coleção(ões), conferido"},
		{"info", "teste de restauração real: restaurando num servidor descartável"},
		{"info", "teste de restauração: A restaurado com 3 tabela(s)/coleção(ões) (igual à origem)"},
		{"warn", "teste de restauração: o tempo do teste (1h14, pelo tamanho de 3.6 GiB dos dumps) acabou com 1 de 3 banco(s) conferidos; não testados: B, C"},
		{"error", "TESTE DE RESTAURAÇÃO FALHOU: tempo do teste esgotado (1h14): 1 de 3 banco(s) restauraram e conferem; não testados: B, C"},
	})
	saved, total, tested, ok := d.DBCounts()
	if saved != 3 || total != 3 || tested != 3 || ok != 1 || !d.RestoreFailed {
		t.Fatalf("contagem: salvos %d/%d, testados %d, ok %d, falhou %v", saved, total, tested, ok, d.RestoreFailed)
	}
	for _, x := range d.DBs {
		if x.Name != "A" && !strings.Contains(x.RestoreNote, "não testado") {
			t.Errorf("%s sem a nota de não testado: %+v", x.Name, x)
		}
	}
}
