package agentsrv

import (
	"testing"
	"time"
)

// A autorização de outro agente vale só para aquele job/execução e só até vencer.
func TestAutorizacaoDeOutroServidor(t *testing.T) {
	grants.Lock()
	grants.m[grantKey{agent: 5, job: 9}] = grant{owner: 2, exp: time.Now().Add(time.Hour)}
	grants.m[grantKey{agent: 5, run: "r1"}] = grant{owner: 2, exp: time.Now().Add(time.Hour)}
	grants.m[grantKey{agent: 6, job: 9}] = grant{owner: 2, exp: time.Now().Add(-time.Second)}
	grants.Unlock()
	t.Cleanup(func() { grants.Lock(); grants.m = map[grantKey]grant{}; grants.Unlock() })
	if !jobGranted(5, 9) || jobGranted(5, 10) || jobGranted(7, 9) {
		t.Fatal("autorização por job")
	}
	if jobGranted(6, 9) {
		t.Fatal("autorização vencida")
	}
	if o, ok := runOwner(5, "r1"); !ok || o != 2 {
		t.Fatalf("dono da execução: %d %v", o, ok)
	}
	if _, ok := runOwner(5, "r2"); ok {
		t.Fatal("outra execução")
	}
}
