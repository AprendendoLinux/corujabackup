package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/cloud/cloudtest"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Vários storages por job, de ponta a ponta: o backup vai ao OneDrive (principal) e ao Google Drive (cópia), cada um
// conferido pelo Server com a retenção dele; o arquivo do agente sai (keep 0) só depois dos dois. Sem o arquivo no
// principal, a extração busca na cópia.
func TestCopiaEmOutraNuvemDePontaAPonta(t *testing.T) {
	od := cloudtest.NewGraph("cid")
	defer od.Close()
	gd := cloudtest.NewDrive("gid")
	defer gd.Close()
	r := newRig(t, cloudmgr.Endpoints{MSDevice: od.URL + "/devicecode", MSToken: od.URL + "/token", Graph: od.GraphURL(),
		GDevice: gd.URL + "/device/code", GToken: gd.URL + "/token", GAPI: gd.APIURL(), GUpload: gd.UploadURL()})
	odID := r.connectCloud(cloud.TypeOneDrive, cloudmgr.AccountConfig{ClientID: "cid", HardDelete: true})
	gdID := r.connectCloud(cloud.TypeGDrive, cloudmgr.AccountConfig{ClientID: "gid", ClientSecret: "segredo"})
	ctx := context.Background()

	copyFolder := "Copia/srv-e2e/duplo"
	for _, n := range []string{"srv-e2e_duplo_2026-11-01_00h-10m-00s.tar.gz", "srv-e2e_duplo_2026-11-02_00h-10m-00s.tar.gz"} {
		gd.Put(copyFolder, n, []byte("antigo"))
	}
	jid := r.newJob("duplo", odID, 0, 5)
	if err := r.st.ReplaceJobCopies(ctx, jid, []store.JobCopy{{CloudAccountID: gdID, CloudFolder: copyFolder, CloudKeep: 2}}); err != nil {
		t.Fatal(err)
	}
	copies, _ := r.st.JobCopies(ctx, jid)
	r.srv.PushJobs(ctx, r.agent.ID)
	time.Sleep(300 * time.Millisecond)

	run := r.runNow(jid)
	if run.Status != "ok" || run.CloudStatus != "ok" || run.CloudVerifiedBy != "quickxor" {
		t.Fatalf("execução: %+v\n%s", run, r.logs(run))
	}
	rc, _ := r.st.RunCopies(ctx, run.ID)
	if len(rc) != 1 || rc[0].Status != "ok" || rc[0].VerifiedBy != "md5" || rc[0].AccountID != gdID || rc[0].Path != copyFolder+"/"+run.OutputName || rc[0].Label != "nuvem-gdrive" {
		t.Fatalf("resultado da cópia: %+v\n%s", rc, r.logs(run))
	}
	names := gd.Names(copyFolder)
	if len(names) != 2 || !bytes.Equal(gd.Content(copyFolder, run.OutputName), od.Content("Coruja Backup/srv-e2e/duplo", run.OutputName)) {
		t.Fatalf("a cópia deveria ter o arquivo novo, igual ao principal, e a retenção dela (2): %v", names)
	}
	if lf := localFiles(t, r.bkDir); len(lf) != 0 {
		t.Fatalf("keep 0: com o principal e a cópia conferidos, o arquivo do agente sai: %v", lf)
	}
	if l := r.logs(run); !strings.Contains(l, "cópia 1 de 1: enviando para nuvem-gdrive") || !strings.Contains(l, "cópia em nuvem-gdrive: "+copyFolder) {
		t.Fatalf("log:\n%s", l)
	}

	// some do principal: a extração busca na cópia (o Server lê do Google Drive pelo copy_id)
	od.Remove("Coruja Backup/srv-e2e/duplo", run.OutputName)
	if err := r.srv.Action(r.agent.ID, &pb.AgentAction{Kind: "extract", RunUid: run.UID, JobId: jid, FileName: run.OutputName, Subdir: "e2e", Target: "da-copia", Sha256: run.SHA256}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(r.bkDir, "restores", "da-copia", "srv", "app", "index.html")
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(dest); err == nil && string(b) == "olá mundo" {
			dest = ""
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if dest != "" {
		t.Fatalf("a extração pela cópia não aconteceu:\n%s", r.logs(run))
	}

	// a cópia falha (o Google Drive recusa): o backup fica com aviso e o arquivo do agente é preservado
	gd.FailPuts = 1000
	run2 := r.runNow(jid)
	rc2, _ := r.st.RunCopies(ctx, run2.ID)
	if run2.Status != "warning" || run2.CloudStatus != "ok" || len(rc2) != 1 || rc2[0].Status != "failed" || rc2[0].CopyID != copies[0].ID {
		t.Fatalf("com a cópia falhando: %+v %+v\n%s", run2, rc2, r.logs(run2))
	}
	if lf := localFiles(t, r.bkDir); len(lf) != 1 {
		t.Fatalf("com a cópia falhando, o arquivo do agente fica: %v", lf)
	}
	if !strings.HasPrefix(run2.Error, store.CopyWarnPrefix) || !strings.Contains(run2.Error, "nuvem-gdrive") {
		t.Fatalf("o aviso deveria dizer qual cópia falhou: %q", run2.Error)
	}

	// reenvio à cópia: conferida, a execução volta a sucesso e o arquivo do agente sai (keep 0)
	gd.FailPuts = 0
	if err := r.srv.Action(r.agent.ID, &pb.AgentAction{Kind: "reupload", RunUid: run2.UID, JobId: jid, FileName: run2.OutputName, Subdir: "e2e", CopyId: copies[0].ID, RemoveLocal: true}); err != nil {
		t.Fatal(err)
	}
	fixed := r.waitRun(run2.UID, func(x *store.Run) bool { return x.CopiesOK == 1 }, "cópia reenviada")
	if fixed.Status != "ok" || fixed.Error != "" || fixed.CopiesTotal != 1 {
		t.Fatalf("depois do reenvio à cópia: %+v\n%s", fixed, r.logs(fixed))
	}
	if gd.Content(copyFolder, run2.OutputName) == nil {
		t.Fatalf("a cópia deveria ter o arquivo: %v", gd.Names(copyFolder))
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(localFiles(t, r.bkDir)) != 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if lf := localFiles(t, r.bkDir); len(lf) != 0 {
		t.Fatalf("com tudo conferido, o arquivo do agente sai: %v\n%s", lf, r.logs(fixed))
	}
	if l := r.logs(fixed); !strings.Contains(l, "reenviando "+run2.OutputName) || !strings.Contains(l, "para a cópia em nuvem-gdrive") {
		t.Fatalf("log do reenvio:\n%s", l)
	}
}
