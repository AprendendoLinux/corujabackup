package agentcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
)

// Execução interrompida (0.0.72): o agente foi reiniciado no meio de um backup em pasta. A execução seguinte retoma a pasta
// provisória em vez de apagá-la: aproveita o que está completo e não mudou na origem desde o início daquela execução
// (o SHA-256 sai do próprio destino, relido), regrava o que ficou pela metade ou mudou, retira o que não
// existe mais na origem e apaga as pastas provisórias mais antigas. O resultado é igual à origem.
func TestRetomaPastaDeExecucaoInterrompida(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	src := filepath.Join(root, "srv")
	big := noise(200<<10, 7)
	write(t, filepath.Join(src, "a.txt"), "a v1")
	write(t, filepath.Join(src, "grande.bin"), big)
	write(t, filepath.Join(src, "dir", "c.txt"), "c v1")
	write(t, filepath.Join(src, "metade.bin"), big)
	write(t, filepath.Join(src, "mudou.txt"), "mudou v2")
	os.Symlink("a.txt", filepath.Join(src, "atalho"))

	// a execução interrompida começou depois de a origem ser criada (o ctime, que não dá para recuar, é anterior a ela);
	// a seguinte, 30 min depois. mudou.txt foi alterado depois do início da interrompida.
	t0 := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	now := t0.Add(30 * time.Minute)
	old := t0.Add(-time.Hour)
	filepath.Walk(src, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })
	future := t0.Add(time.Minute)
	os.Chtimes(filepath.Join(src, "mudou.txt"), future, future)

	dest := filepath.Join(bk, "pasta")
	name := "pasta-" + t0.Format("20060102-150405")
	part := filepath.Join(dest, name+netdest.PartSuffix)
	put := func(rel, content string) { write(t, filepath.Join(part, rel), content) }
	put("srv/a.txt", "a v1")
	put("srv/grande.bin", big)
	put("srv/dir/c.txt", "c v1")
	put("srv/metade.bin", big[:len(big)/3])             // a gravação parou no meio
	put("srv/mudou.txt", "mudou v1")                    // mesmo tamanho, mas a origem mudou depois
	put("srv/sumiu.txt", "apagado da origem depois")    // não existe mais na origem
	put("srv/velha/x.txt", "pasta que sumiu da origem") // idem, uma pasta inteira
	older := filepath.Join(dest, "pasta-"+t0.Add(-24*time.Hour).Format("20060102-150405")+netdest.PartSuffix)
	write(t, filepath.Join(older, "srv", "lixo.txt"), "de uma interrupção mais antiga")

	tg, err := netdest.LocalTarget(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer tg.Close()
	var mu sync.Mutex
	var logs []string
	h := Hooks{Logf: func(level, f string, a ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); mu.Unlock() }}
	job := FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}
	res, err := RunDir(context.Background(), job, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, now, h)
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(logs, "\n"))
	}
	all := strings.Join(logs, "\n")
	got := tree(t, filepath.Join(dest, res.OutputName))
	delete(got, dirManifest)
	if d := diff(tree(t, root), got); d != "" {
		t.Fatalf("a pasta retomada difere da origem: %s\n%s", d, all)
	}
	if !strings.Contains(all, "continuando a execução interrompida") ||
		!strings.Contains(all, "retomada: 3 arquivo(s) aproveitado(s)") ||
		!strings.Contains(all, "2 regravado(s)") || !strings.Contains(all, "2 item(ns) que não existem mais na origem retirado(s)") {
		t.Fatalf("log da retomada:\n%s", all)
	}
	left, _ := os.ReadDir(dest)
	if len(left) != 1 || left[0].Name() != res.OutputName {
		t.Fatalf("só a pasta final deveria sobrar (a provisória mais antiga é apagada): %v", left)
	}
	for _, f := range []string{"/srv/a.txt", "/srv/grande.bin", "/srv/mudou.txt", "/srv/metade.bin"} {
		if m, ok := res.Snapshot.Files.Get(f); !ok || m.H == "" {
			t.Fatalf("%s no catálogo, com o SHA-256: %+v", f, m)
		}
	}
	if res.BytesOutput < int64(2*len(big)) {
		t.Fatalf("o tamanho conta o que foi aproveitado: %d", res.BytesOutput)
	}
}

// Sem nada para retomar, nada muda: e uma falha com pouco gravado não deixa a pasta provisória.
func TestFalhaComPoucoGravadoApagaAPastaProvisoria(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv", "a.txt"), "a")
	dest := filepath.Join(bk, "pasta")
	tg, _ := netdest.LocalTarget(dest)
	defer tg.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunDir(ctx, FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, time.Now(), discard()); err == nil {
		t.Fatal("cancelado deveria falhar")
	}
	if left, _ := os.ReadDir(dest); len(left) != 0 {
		t.Fatalf("a pasta provisória deveria sair: %v", left)
	}
}

// Backup em pasta (0.0.73): a fase é "copiando os arquivos" (nada é compactado) e o andamento é em bytes, não em itens:
// com um arquivo grande e muitos pequenos, o percentual acompanha o volume.
func TestAndamentoDoBackupEmPastaEmBytes(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv", "grande.bin"), noise(512<<10, 3))
	for i := 0; i < 20; i++ {
		write(t, filepath.Join(root, "srv", "p", fmt.Sprintf("%02d.txt", i)), "x")
	}
	dest := filepath.Join(bk, "pasta")
	tg, _ := netdest.LocalTarget(dest)
	defer tg.Close()
	m := NewMeter(nil)
	if _, err := RunDir(WithMeter(context.Background(), m), FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, time.Now(), discard()); err != nil {
		t.Fatal(err)
	}
	st := m.State()
	want := int64(512<<10 + 20)
	if st.Phase != PhaseCopyFiles || st.Unit != UnitBytes || st.Done != want || st.Total != want {
		t.Fatalf("andamento: %+v (esperava %d bytes)", st, want)
	}
}

// Parar o agente (SIGTERM: cancelamento sem causa) mantém a pasta provisória para a próxima execução continuar; o
// cancelamento pedido no painel (ErrUserCancel) a apaga (0.0.74).
func TestPararOAgenteMantemAPastaProvisoria(t *testing.T) {
	old := keepPartMin
	keepPartMin = 0
	defer func() { keepPartMin = old }()
	for _, tc := range []struct {
		cause error
		keep  bool
	}{{nil, true}, {ErrUserCancel, false}} {
		root, bk := t.TempDir(), t.TempDir()
		write(t, filepath.Join(root, "srv", "a.txt"), "a")
		dest := filepath.Join(bk, "pasta")
		tg, _ := netdest.LocalTarget(dest)
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(tc.cause)
		RunDir(ctx, FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, time.Now(), discard())
		tg.Close()
		left, _ := os.ReadDir(dest)
		if got := len(left) == 1 && strings.HasSuffix(left[0].Name(), netdest.PartSuffix); got != tc.keep {
			t.Fatalf("causa %v: pasta provisória mantida = %v, esperava %v (%v)", tc.cause, got, tc.keep, left)
		}
	}
}

// Parar no painel escolhendo "manter o que já foi copiado" (0.0.98) deixa a pasta provisória para a próxima execução
// continuar, por menor que seja; "excluir" a apaga, e diz isso no log.
func TestCancelarNoPainelMantemOuApagaAPastaProvisoria(t *testing.T) {
	for _, tc := range []struct {
		cause error
		keep  bool
		log   string
	}{{ErrUserCancelKeep, true, "fica no storage, como pedido"}, {ErrUserCancel, false, "foi apagada do storage, como pedido"}} {
		root, bk := t.TempDir(), t.TempDir()
		write(t, filepath.Join(root, "srv", "a.txt"), "a")
		dest := filepath.Join(bk, "pasta")
		tg, _ := netdest.LocalTarget(dest)
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(tc.cause)
		var logs []string
		h := Hooks{Logf: func(level, f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
		RunDir(ctx, FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, time.Now(), h)
		tg.Close()
		left, _ := os.ReadDir(dest)
		if got := len(left) == 1 && strings.HasSuffix(left[0].Name(), netdest.PartSuffix); got != tc.keep {
			t.Fatalf("causa %v: pasta provisória mantida = %v, esperava %v (%v)", tc.cause, got, tc.keep, left)
		}
		if all := strings.Join(logs, "\n"); !strings.Contains(all, tc.log) {
			t.Fatalf("causa %v: o log deveria dizer %q:\n%s", tc.cause, tc.log, all)
		}
	}
	if !errors.Is(ErrUserCancelKeep, ErrUserCancel) {
		t.Fatal("manter também é cancelamento pedido no painel")
	}
}

// Uma continuação interrompida de novo deixa a pasta com o nome (o carimbo) da execução original: a terceira tentativa
// compara a origem com o início verdadeiro, não com o da segunda (0.0.75).
func TestContinuacaoInterrompidaMantemOInicioOriginal(t *testing.T) {
	old := keepPartMin
	keepPartMin = 0
	defer func() { keepPartMin = old }()
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "srv", "a.txt"), "a")
	dest := filepath.Join(bk, "pasta")
	orig := "pasta-20261212-000101" + netdest.PartSuffix
	write(t, filepath.Join(dest, orig, "srv", "a.txt"), "a")
	tg, _ := netdest.LocalTarget(dest)
	defer tg.Close()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(nil) // o agente parou no meio da continuação
	RunDir(ctx, FilesJob{Name: "Pasta", Paths: []string{"/srv"}, Subdir: "pasta", Keep: 2}, dirTarget{t: tg, dest: dest}, root, bk, time.UTC,
		time.Date(2026, 12, 12, 20, 15, 9, 0, time.UTC), discard())
	left, _ := os.ReadDir(dest)
	if len(left) != 1 || left[0].Name() != orig {
		t.Fatalf("a pasta deveria continuar com o nome original %s: %v", orig, left)
	}
}

// Origens aninhadas (/mnt/dados e /usr/local/bin): as pastas acima delas (/mnt, /usr, /usr/local) não estão no catálogo,
// e a retomada as apagava inteiras com todo o backup dentro (caso real: 765 GiB, sobrou só /etc). 0.0.76.
func TestRetomadaComOrigensAninhadasNaoApagaOBackup(t *testing.T) {
	root, bk := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "etc", "hosts"), "h")
	write(t, filepath.Join(root, "mnt", "dados", "a.txt"), "a v1")
	write(t, filepath.Join(root, "mnt", "dados", "sub", "b.txt"), "b v1")
	write(t, filepath.Join(root, "usr", "local", "bin", "x"), "x")
	write(t, filepath.Join(root, "mnt", "outra", "fora.txt"), "fora do job")
	t0 := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	old := t0.Add(-time.Hour)
	filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })
	dest := filepath.Join(bk, "pasta")
	part := filepath.Join(dest, "pasta-"+t0.Format("20060102-150405")+netdest.PartSuffix)
	write(t, filepath.Join(part, "etc", "hosts"), "h")
	write(t, filepath.Join(part, "mnt", "dados", "a.txt"), "a v1")
	write(t, filepath.Join(part, "mnt", "dados", "sub", "b.txt"), "b v1")
	write(t, filepath.Join(part, "mnt", "lixo", "velho.txt"), "sumiu da origem") // fora das origens: sai
	tg, _ := netdest.LocalTarget(dest)
	defer tg.Close()
	var logs []string
	h := Hooks{Logf: func(level, f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
	job := FilesJob{Name: "Pasta", Paths: []string{"/etc", "/mnt/dados", "/usr/local/bin"}, Subdir: "pasta", Keep: 2}
	res, err := RunDir(context.Background(), job, dirTarget{t: tg, dest: dest}, root, bk, time.UTC, t0.Add(30*time.Minute), h)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(logs, "\n")
	out := filepath.Join(dest, res.OutputName)
	for _, f := range []string{"etc/hosts", "mnt/dados/a.txt", "mnt/dados/sub/b.txt", "usr/local/bin/x"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Fatalf("%s sumiu do backup retomado: %v\n%s", f, err, all)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "mnt", "lixo")); err == nil {
		t.Fatalf("a pasta que saiu da origem deveria ser retirada")
	}
	if !strings.Contains(all, "retomada: 3 arquivo(s) aproveitado(s)") {
		t.Fatalf("log:\n%s", all)
	}
}
