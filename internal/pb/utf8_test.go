package pb

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestFixUTF8DeixaAMensagemEnviavel(t *testing.T) {
	latin1 := "/var/data/volume/cadsoc/01853060-Jacques-Atualiza\xe7\xe3o-01.jpeg" // "ção" em Latin-1
	m := &AgentMessage{Body: &AgentMessage_RunReport{RunReport: &RunReport{
		RunUid: "u1", Phase: "compress", PhaseDetail: "compactando " + latin1, Error: "ok \xff",
		Logs: []*LogLine{{Level: "warn", Text: "ignorado: " + latin1}, {Level: "info", Text: "normal ção"}},
	}}}
	if _, err := proto.Marshal(m); err == nil {
		t.Fatal("o protobuf deveria recusar o texto inválido (é o erro que derrubava o canal)")
	}
	if !FixUTF8(m) {
		t.Fatal("deveria ter mudado")
	}
	if _, err := proto.Marshal(m); err != nil {
		t.Fatalf("ainda inválida: %v", err)
	}
	rr := m.GetRunReport()
	if rr.PhaseDetail != "compactando /var/data/volume/cadsoc/01853060-Jacques-Atualiza�o-01.jpeg" || rr.Logs[1].Text != "normal ção" || rr.RunUid != "u1" {
		t.Fatalf("%q %q", rr.PhaseDetail, rr.Logs[1].Text)
	}
	if FixUTF8(m) {
		t.Fatal("mensagem já válida não deveria mudar")
	}
	if FixUTF8(nil) {
		t.Fatal("nil")
	}
}
