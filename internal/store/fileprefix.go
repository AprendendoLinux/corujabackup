package store

import (
	"context"

	"github.com/AprendendoLinux/corujabackup/internal/bkname"
	"github.com/AprendendoLinux/corujabackup/internal/slug"
)

// JobFilePrefix é o prefixo dos arquivos de backup do job (0.0.36): <agente>_<job>, com o nome do agente no painel. Se o
// agente não for encontrado, devolve o formato antigo (só o job), que continua reconhecido em todo lugar.
func (s *Store) JobFilePrefix(ctx context.Context, j *Job) string {
	a, err := s.AgentByID(ctx, j.AgentID)
	if err != nil {
		return slug.Of(j.Name)
	}
	return bkname.Prefix(a.Name, j.Name)
}
