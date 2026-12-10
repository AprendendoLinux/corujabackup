package agentsrv

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const fetchChunk = 1 << 20

// FetchBackup (gRPC) entrega ao agente um arquivo de backup que só está na nuvem (restauração, extração, download), ou
// só um trecho dele (offset/length): com o índice de blocos do catálogo, o agente pede só o que precisa.
// O agente só recebe arquivos dos próprios jobs (ou de um job que está autorizado a restaurar, 0.0.65), e só os que a
// execução registrou como enviados à nuvem.
func (s *Server) FetchBackup(req *pb.FetchRequest, stream grpc.ServerStreamingServer[pb.FetchChunk]) error {
	ctx := stream.Context()
	a, err := s.authenticate(ctx)
	if err != nil {
		return err
	}
	if s.Cloud == nil {
		return status.Error(codes.Unavailable, "o Server não tem acesso às contas de nuvem")
	}
	job, err := s.Store.GetJob(ctx, req.JobId)
	if err != nil || (job.AgentID != a.ID && !jobGranted(a.ID, job.ID)) { // outro agente só com autorização (0.0.65)
		return status.Error(codes.NotFound, "job desconhecido")
	}
	if job.CloudAccountID == nil {
		return status.Error(codes.FailedPrecondition, "este job não envia para a nuvem")
	}
	if req.Offset < 0 || req.Length < 0 {
		return status.Error(codes.InvalidArgument, "trecho inválido")
	}
	accountID, cloudPath := *job.CloudAccountID, ""
	if req.CopyId != 0 { // cópia em outro storage (0.0.47): o storage em que aquela execução gravou a cópia
		if _, err := s.Store.CopyOf(ctx, job, req.CopyId); err != nil {
			return status.Error(codes.NotFound, "esta cópia não existe mais no job")
		}
		rc, err := s.Store.RunCopyByOutput(ctx, job.ID, req.CopyId, req.FileName)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (rc.Status != "ok" || rc.Path == "" || rc.AccountID == 0)) {
			return status.Error(codes.NotFound, fmt.Sprintf("%s não consta como gravado nesta cópia", req.FileName))
		}
		if err != nil {
			return status.Error(codes.Internal, "falha ao consultar o histórico")
		}
		accountID, cloudPath = rc.AccountID, rc.Path
	} else {
		run, err := s.Store.RunByOutput(ctx, job.ID, req.FileName)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (run.CloudStatus != "ok" || run.CloudPath == "")) {
			return status.Error(codes.NotFound, fmt.Sprintf("%s não consta como enviado à nuvem", req.FileName))
		}
		if err != nil {
			return status.Error(codes.Internal, "falha ao consultar o histórico")
		}
		cloudPath = run.CloudPath
	}
	folder, name := path.Split(cloudPath)
	body, size, err := s.Cloud.OpenRange(ctx, accountID, strings.TrimSuffix(folder, "/"), name, req.Offset, req.Length)
	if errors.Is(err, cloud.ErrNotFound) { // apagado da nuvem: o agente usa isso para saber que a cadeia quebrou (0.0.36)
		return status.Error(codes.NotFound, name+" não está mais na nuvem")
	}
	if err != nil {
		slog.Warn("não foi possível ler da nuvem para o agente", "agente", a.Name, "arquivo", cloudPath, "erro", err.Error())
		return status.Error(codes.Unavailable, "não foi possível ler "+name+" da nuvem: "+err.Error())
	}
	defer body.Close()
	if req.Length != 1 { // 1 byte é só a conferência da cadeia antes de um incremental: sem poluir o log
		slog.Info("entregando arquivo da nuvem ao agente", "agente", a.Name, "arquivo", cloudPath, "início", req.Offset, "bytes", size)
	}
	if err := stream.Send(&pb.FetchChunk{Size: size}); err != nil {
		return err
	}
	buf := make([]byte, fetchChunk)
	for {
		n, rerr := io.ReadFull(body, buf)
		if n > 0 {
			if err := stream.Send(&pb.FetchChunk{Data: buf[:n]}); err != nil { // o HTTP/2 segura a leitura se o agente for lento
				return err
			}
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			return nil
		}
		if rerr != nil {
			return status.Error(codes.Unavailable, "a leitura da nuvem falhou: "+rerr.Error())
		}
	}
}
