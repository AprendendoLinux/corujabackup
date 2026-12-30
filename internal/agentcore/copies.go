package agentcore

// Vários storages por job (0.0.47): depois do storage principal, o mesmo arquivo vai a cada cópia (outra nuvem, outro
// storage de rede ou S3). Cada cópia é um JobSpec "virtual" (o do job com o storage da cópia), e assim o envio, a
// conferência, a retenção e a leitura usam o mesmo caminho do storage principal. Nas nuvens, o pedido ao Server leva
// o copy_id, e o Server usa o storage da cópia.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
)

// copySpec devolve o spec do job com o storage da cópia no lugar do principal.
func copySpec(spec *pb.JobSpec, cp *pb.CopySpec) *pb.JobSpec {
	s := proto.Clone(spec).(*pb.JobSpec)
	s.Copies, s.CopyId = nil, cp.CopyId
	s.CloudAccountId, s.CloudFolder, s.Dest = cp.CloudAccountId, cp.CloudFolder, nil
	if cp.Dest != nil {
		d := proto.Clone(cp.Dest).(*pb.DestSpec)
		d.Direct = false
		s.Dest = d
	}
	return s
}

func copyName(cp *pb.CopySpec) string {
	if cp.Label != "" {
		return cp.Label
	}
	if cp.Dest != nil {
		return "storage " + cp.Dest.Type
	}
	return "nuvem"
}

// sendCopies envia o arquivo do backup a cada cópia do job, uma depois da outra. Uma cópia que falha não impede as
// outras (nem muda o storage principal): o resultado de cada uma vai no relatório. spaceWarns: quantas cópias avisaram
// que a nuvem delas está ficando sem espaço (0.0.100).
func (c *Core) sendCopies(ctx context.Context, spec *pb.JobSpec, runUID string, res Result, logf func(level, f string, a ...any)) (out []*pb.CopyResult, spaceWarns int) {
	for i, cp := range spec.Copies {
		r := &pb.CopyResult{CopyId: cp.CopyId, Label: copyName(cp)}
		out = append(out, r)
		if ctx.Err() != nil {
			r.Status, r.Error = "skipped", "a execução foi interrompida"
			continue
		}
		cs := copySpec(spec, cp)
		logf("info", "cópia %d de %d: enviando para %s (%s)", i+1, len(spec.Copies), r.Label, cp.CloudFolder)
		MeterFrom(ctx).Phase(PhaseCopying, fmt.Sprintf("cópia %d de %d: %s", i+1, len(spec.Copies), r.Label), UnitBytes, res.BytesOutput)
		info, err := c.upload(ctx, cs, runUID, res, Hooks{Logf: logf}, nil)
		if err != nil {
			r.Status, r.Error = "failed", err.Error()
			if ctx.Err() == nil {
				logf("error", "a cópia em %s falhou: %v", r.Label, err)
			}
			continue
		}
		r.Status, r.Path, r.Hash, r.VerifiedBy = "ok", info.Path, info.Hash, info.VerifiedBy
		logf("info", "cópia em %s: %s (verificado por %s)", r.Label, info.Path, info.VerifiedBy)
		for _, l := range info.Retention {
			logf("info", "cópia em %s: %s", r.Label, l)
		}
		if info.SpaceWarn != "" {
			logf("warn", "cópia em %s: %s", r.Label, info.SpaceWarn)
			spaceWarns++
		}
	}
	return out, spaceWarns
}

// CopyWarnPrefix abre o erro de uma execução cujo único aviso é uma cópia que falhou: o Server o desfaz quando o
// reenvio deixa todas as cópias conferidas.
const CopyWarnPrefix = "o backup está no storage principal, mas falhou a cópia em "

func failedCopies(list []*pb.CopyResult) string {
	var out []string
	for _, r := range list {
		if r.Status != "ok" {
			out = append(out, r.Label+" ("+r.Error+")")
		}
	}
	return strings.Join(out, "; ")
}

func copiesOK(list []*pb.CopyResult) bool {
	for _, r := range list {
		if r.Status != "ok" {
			return false
		}
	}
	return true
}

// checkCopiesChain confere se cada cópia tem a cadeia do incremental: uma cópia sem uma parte não teria como restaurar
// o próximo incremental, então o backup vira full (e todas as cópias recebem uma cadeia nova). Uma cópia que não deu
// para conferir não força nada (como no storage principal).
func (c *Core) checkCopiesChain(ctx context.Context, spec *pb.JobSpec, snap *Snapshot, logf func(level, f string, a ...any)) (string, bool) {
	for _, cp := range spec.Copies {
		cc, err := c.checkChainIfArchive(ctx, copySpec(spec, cp), snap)
		if err != nil {
			logf("warn", "não foi possível conferir se a cadeia está na cópia em %s (%v)", copyName(cp), err)
			continue
		}
		if len(cc.missing) > 0 {
			return "a cópia em " + copyName(cp) + ": " + cc.brokenReason(), true
		}
	}
	return "", false
}

// openFromCopies tenta abrir o arquivo name em cada cópia do job (quando o storage principal falhou).
func (c *Core) openFromCopies(ctx context.Context, spec *pb.JobSpec, try func(*pb.JobSpec) error) error {
	if spec == nil || len(spec.Copies) == 0 {
		return errors.New("sem cópias")
	}
	var last error
	for _, cp := range spec.Copies {
		if err := try(copySpec(spec, cp)); err != nil {
			last = err
			continue
		}
		return nil
	}
	return last
}
