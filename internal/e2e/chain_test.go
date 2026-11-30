package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/cloud/cloudtest"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
)

// Job incremental que só guarda na nuvem: o full da cadeia é apagado na nuvem. O Server responde "não está mais na
// nuvem" e o agente faz um full novo (com aviso) em vez de um incremental impossível de restaurar.
func TestFullApagadoDaNuvemViraFull(t *testing.T) {
	fake := cloudtest.NewGraph("cid")
	defer fake.Close()
	r := newRig(t, cloudmgr.Endpoints{MSDevice: fake.URL + "/devicecode", MSToken: fake.URL + "/token", Graph: fake.GraphURL()})
	cid := r.connectCloud(cloud.TypeOneDrive, cloudmgr.AccountConfig{ClientID: "cid", HardDelete: true})
	jid := r.newJob("cadeia", cid, 0, 10) // sem cópia local: a cadeia só existe na nuvem
	ctx := context.Background()
	j, err := r.st.GetJob(ctx, jid)
	if err != nil {
		t.Fatal(err)
	}
	j.BackupMode, j.FullWeekday = "incremental", (int(time.Now().UTC().Weekday())+3)%7 // hoje não é dia de full
	if err := r.st.UpdateJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	r.srv.PushJobs(ctx, r.agent.ID)
	time.Sleep(300 * time.Millisecond)

	full := r.runNow(jid)
	if full.Status != "ok" || full.BackupKind != "full" || full.CloudStatus != "ok" {
		t.Fatalf("primeiro: %+v\n%s", full, r.logs(full))
	}
	inc := r.runNow(jid)
	if inc.Status != "ok" || inc.BackupKind != "incremental" {
		t.Fatalf("segundo deveria ser incremental: %+v\n%s", inc, r.logs(inc))
	}

	delete(fake.Files, "Coruja Backup/srv-e2e/cadeia/"+full.OutputName) // alguém apagou o full na nuvem
	novo := r.runNow(jid)
	l := r.logs(novo)
	if novo.Status != "warning" || novo.BackupKind != "full" || !strings.Contains(l, full.OutputName+" da cadeia não foi encontrado em nuvem") {
		t.Fatalf("sem o full na nuvem, deveria virar full com aviso: %s %s\n%s", novo.Status, novo.BackupKind, l)
	}
	if depois := r.runNow(jid); depois.Status != "ok" || depois.BackupKind != "incremental" {
		t.Fatalf("a cadeia nova deveria seguir normal: %+v\n%s", depois, r.logs(depois))
	}
}
