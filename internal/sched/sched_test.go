package sched

import (
	"testing"
	"time"
)

func TestParseEProximoNoFuso(t *testing.T) {
	sc, err := Parse("10 0 * * *", "America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-11-26 02:00 UTC = 25/11 23:00 em São Paulo (UTC-3): o próximo 00:10 local é 26/11 00:10 = 03:10 UTC
	got := sc.Next(time.Date(2026, 11, 26, 2, 0, 0, 0, time.UTC))
	if want := time.Date(2026, 11, 26, 3, 10, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("esperava %v, veio %v", want, got)
	}
}

func TestPrev(t *testing.T) {
	sc, _ := Parse("0 */6 * * *", "UTC")
	now := time.Date(2026, 11, 26, 14, 0, 0, 0, time.UTC)
	if got := sc.Prev(now.Add(-36*time.Hour), now); !got.Equal(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("%v", got)
	}
	if got := sc.Prev(now.Add(-time.Hour), now); !got.IsZero() {
		t.Fatalf("não havia disparo na última hora: %v", got)
	}
}

func TestInvalidos(t *testing.T) {
	for _, c := range [][2]string{{"@daily", "UTC"}, {"* * * *", "UTC"}, {"61 * * * *", "UTC"}, {"0 0 * * *", "Marte/Phobos"}, {"", "UTC"}} {
		if _, err := Parse(c[0], c[1]); err == nil {
			t.Fatalf("aceitou %v", c)
		}
	}
}

// Dias da semana em que a agenda roda (0.0.82), no fuso do job, para o dia do backup full caber nela.
func TestDiasDaSemanaDaAgenda(t *testing.T) {
	week := func(ds ...int) (out [7]bool) {
		for _, d := range ds {
			out[d] = true
		}
		return
	}
	for spec, want := range map[string][7]bool{
		"0 21 * * 1-5":   week(1, 2, 3, 4, 5),
		"0 21 * * 1,3,5": week(1, 3, 5),
		"1 0 * * *":      week(0, 1, 2, 3, 4, 5, 6),
		"0 */6 * * *":    week(0, 1, 2, 3, 4, 5, 6),
		"30 23 * * 0,6":  week(0, 6),
	} {
		sc, err := Parse(spec, "America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		if got, monthly := sc.Weekdays(spec); monthly || got != want {
			t.Errorf("%s: %v (mensal=%v), queria %v", spec, got, monthly, want)
		}
	}
	sc, _ := Parse("0 2 1,15 * *", "America/Sao_Paulo")
	if _, monthly := sc.Weekdays("0 2 1,15 * *"); !monthly {
		t.Error("agenda por dias do mês deveria ser mensal")
	}
	if WeekdayName(0) != "domingo" || WeekdayName(6) != "sábado" {
		t.Error("nomes dos dias")
	}
}
