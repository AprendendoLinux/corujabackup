package agentsrv

import (
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

func TestAndamentoDaLeituraDoBackup(t *testing.T) {
	if _, ok := IndexStatus(7, "run-x"); ok {
		t.Fatal("nada pedido ainda")
	}
	IndexStarted(7, "run-x")
	if st, _ := IndexStatus(7, "run-x"); st.State != "starting" {
		t.Fatalf("logo depois do pedido: %+v", st)
	}
	applyIndex(7, &pb.ActionLog{RunUid: "run-x", Kind: "index", State: "running", Phase: "cataloging", ProgressPct: 43,
		ProgressDone: 6 << 30, ProgressTotal: 14 << 30, ProgressUnit: "bytes", ProgressRate: 90e6, ProgressEtaS: 95})
	st, _ := IndexStatus(7, "run-x")
	if st.State != "running" || st.Pct != 43 || st.Progress == nil || st.Progress.Total != 14<<30 || st.Progress.ETA != 95 {
		t.Fatalf("andamento: %+v", st)
	}
	// pedido repetido durante a leitura não zera o andamento
	IndexStarted(7, "run-x")
	if st, _ := IndexStatus(7, "run-x"); st.State != "running" || st.Pct != 43 {
		t.Fatalf("pedido repetido: %+v", st)
	}
	// outro servidor lendo o mesmo backup é outra leitura
	if _, ok := IndexStatus(8, "run-x"); ok {
		t.Fatal("cada servidor tem a sua leitura")
	}
	applyIndex(7, &pb.ActionLog{RunUid: "run-x", Kind: "index", State: "failed", Message: "o storage recusou a conexão"})
	if st, _ := IndexStatus(7, "run-x"); st.State != "failed" || st.Message != "o storage recusou a conexão" {
		t.Fatalf("falha: %+v", st)
	}
	// nova tentativa depois da falha
	IndexStarted(7, "run-x")
	if st, _ := IndexStatus(7, "run-x"); st.State != "starting" || st.Message != "" {
		t.Fatalf("nova tentativa: %+v", st)
	}
	// sem notícia do agente: dada como interrompida
	indexMu.Lock()
	indexing[indexKey{7, "run-x"}].Updated = time.Now().Add(-indexStale - time.Second)
	indexMu.Unlock()
	if st, _ := IndexStatus(7, "run-x"); st.State != "failed" || st.Message == "" {
		t.Fatalf("leitura sem notícia: %+v", st)
	}
	applyIndex(7, &pb.ActionLog{RunUid: "run-x", Kind: "index", State: "ok", Message: "catálogo com 1200 itens"})
	if st, _ := IndexStatus(7, "run-x"); st.State != "ok" {
		t.Fatalf("concluída: %+v", st)
	}
}
