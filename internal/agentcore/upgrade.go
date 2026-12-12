package agentcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Atualização sem derrubar backup (0.0.72). Enquanto há backup, restauração ou outra ação em andamento, o agente mantém
// BusyFile (com o PID dele) na pasta de dados. O pacote .deb/.rpm consulta o arquivo (coruja-agent ocupado) e, com o
// agente ocupado, instala a versão nova sem reiniciá-lo; o agente percebe que o executável foi trocado e sai assim que
// ficar livre, e o systemd (Restart=always) sobe a versão nova. No Docker, a mesma consulta serve ao Watchtower
// (pré-atualização: 75 = agora não).

// BusyFile é o nome do arquivo de "ocupado", na pasta de dados do agente.
const BusyFile = "ocupado"

// ExitBusy é o código de saída de "coruja-agent ocupado" com o agente ocupado (EX_TEMPFAIL, o que o Watchtower entende
// como "não atualizar agora").
const ExitBusy = 75

// Busy diz se há backup (na fila ou rodando) ou ação (restauração, download, leitura de backup) em andamento.
func (c *Core) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.active) > 0 || len(c.actions) > 0
}

// IsBusy lê BusyFile em dir: ocupado se o arquivo existe e o processo dele ainda está vivo (um arquivo deixado por um
// agente que caiu não conta).
func IsBusy(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, BusyFile))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return false
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

type exeStamp struct {
	ino   uint64
	mtime int64
	size  int64
}

func stampOf(p string) (exeStamp, bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return exeStamp{}, false
	}
	s := exeStamp{mtime: fi.ModTime().UnixNano(), size: fi.Size()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.ino = uint64(st.Ino)
	}
	return s, true
}

// WatchUpgrade mantém BusyFile em dir conforme Busy e, se o executável exe for trocado em disco (pacote atualizado),
// chama restart assim que o agente ficar livre. exe vazio: só o arquivo de ocupado. Roda até ctx terminar.
func (c *Core) WatchUpgrade(ctx context.Context, dir, exe string, every time.Duration, restart func()) {
	file := filepath.Join(dir, BusyFile)
	_ = os.Remove(file) // de uma execução anterior que caiu
	defer os.Remove(file)
	start, watch := stampOf(exe)
	watch = watch && exe != ""
	was, warned := false, false
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		busy := c.Busy()
		if busy != was {
			if busy {
				_ = os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
			} else {
				_ = os.Remove(file)
			}
			was = busy
		}
		if watch {
			if now, ok := stampOf(exe); ok && now != start {
				if !busy {
					c.log.Info("versão nova do agente instalada: reiniciando agora que não há backup nem restauração em andamento")
					_ = os.Remove(file)
					restart()
					return
				}
				if !warned {
					warned = true
					c.log.Info("versão nova do agente instalada: ele reinicia sozinho quando terminar o backup ou a restauração em andamento")
				}
			}
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}
