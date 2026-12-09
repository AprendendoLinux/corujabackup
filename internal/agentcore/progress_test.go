package agentcore

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMeter(t *testing.T) {
	var got []ProgressState
	m := NewMeter(func(s ProgressState) { got = append(got, s) })
	clock := time.Unix(1_000_000, 0)
	m.now = func() time.Time { return clock }

	m.Phase(PhaseUploading, "storage", UnitBytes, 100<<20)
	if len(got) != 1 || got[0].Phase != PhaseUploading || got[0].Pct != 0 {
		t.Fatalf("a troca de fase envia na hora: %+v", got)
	}
	m.Add(1 << 20) // no mesmo segundo: não envia de novo
	if len(got) != 1 {
		t.Fatalf("envio sem esperar o intervalo: %d", len(got))
	}
	for i := 0; i < 10; i++ { // 10 MiB/s durante 10 s
		clock = clock.Add(time.Second)
		m.Add(10 << 20)
	}
	last := got[len(got)-1]
	if last.Pct < 90 || last.Pct > 100 || last.Rate < 9<<20 || last.Rate > 11<<20 {
		t.Fatalf("andamento: %+v", last)
	}
	if last.ETA > 2 {
		t.Fatalf("tempo restante: %+v", last)
	}
	// leitor: conta o que passa
	m.Phase(PhaseVerifying, "x", UnitBytes, 5)
	b := make([]byte, 5)
	if _, err := m.Reader(strings.NewReader("abcde")).Read(b); err != nil || m.State().Done != 5 {
		t.Fatalf("leitor: %v %+v", err, m.State())
	}
	// sem medidor no contexto: tudo funciona sem efeito
	var nm *Meter = MeterFrom(context.Background())
	nm.Phase(PhaseArchiving, "", UnitBytes, 1)
	nm.Add(1)
	if r := nm.Reader(strings.NewReader("ok")); r == nil {
		t.Fatal("leitor nulo")
	}
}
