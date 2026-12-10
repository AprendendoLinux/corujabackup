package mikrotik

// Restauração no equipamento (0.0.65): o arquivo do backup é enviado ao roteador por SFTP e aplicado.
//   - .backup: /system backup load (só no mesmo modelo; traz usuários e senhas). O roteador reinicia.
//   - .rsc "zerar e aplicar": /system reset-configuration no-defaults=yes run-after-reset=<arquivo>. O export não tem
//     os usuários, então o script recria antes de tudo o usuário que o Coruja usa (com a mesma senha ou chave): sem isso,
//     o roteador voltaria sem o acesso do backup.
//   - .rsc "importar": /import num roteador que já está sem configuração.
// Sem terminal (SSH com comando), o RouterOS não pede confirmação: aplica na hora.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Modos de restauração.
const (
	ModeBackupLoad = "backup_load"
	ModeResetApply = "reset_apply"
	ModeImport     = "import"
)

// Upload grava data no roteador (em flash/ quando existir, como os modelos com memória flash pedem) e devolve o nome
// como o RouterOS o mostra em /file.
func (r *Router) Upload(name string, data []byte) (string, error) {
	sc, err := sftp.NewClient(r.cl)
	if err != nil {
		return "", fmt.Errorf("não foi possível enviar o arquivo por SFTP (o usuário precisa da política ftp): %w", err)
	}
	defer sc.Close()
	dir := ""
	if st, err := sc.Stat("/flash"); err == nil && st.IsDir() {
		dir = "flash/"
	}
	f, err := sc.OpenFile("/"+dir+name, 0x0002|0x0040|0x0200) // O_WRONLY|O_CREATE|O_TRUNC
	if err != nil {
		return "", fmt.Errorf("não foi possível criar %s no roteador: %w", name, err)
	}
	if _, err := io.Copy(f, bytes.NewReader(data)); err != nil {
		f.Close()
		return "", fmt.Errorf("falha ao enviar %s ao roteador: %w", name, err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("falha ao enviar %s ao roteador: %w", name, err)
	}
	// o RouterOS leva um instante para listar o arquivo novo
	for i := 0; i < 20; i++ {
		out, _ := r.run(`/file print terse where name=` + quote(dir+name))
		if strings.Contains(out, dir+name) {
			return dir + name, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return "", fmt.Errorf("%s foi enviado, mas não apareceu na lista de arquivos do roteador", name)
}

// Remove apaga um arquivo do roteador (best effort).
func (r *Router) Remove(name string) {
	_, _ = r.run(`/file remove [find where name=` + quote(name) + `]`)
}

// LoadBackup aplica um .backup; o roteador reinicia em seguida.
func (r *Router) LoadBackup(name, password string) error {
	cmd := "/system backup load name=" + quote(name)
	if password != "" {
		cmd += " password=" + quote(password)
	}
	out, err := r.run(cmd)
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "restored"):
		return nil
	case strings.Contains(low, "password"):
		return errors.New("o roteador recusou a senha do .backup (é a senha definida no job quando o backup foi feito)")
	case err != nil && isDrop(err) && strings.TrimSpace(out) == "":
		return nil // a conexão caiu: o roteador já está reiniciando
	case err != nil:
		return fmt.Errorf("o roteador recusou o .backup: %w", err)
	}
	return fmt.Errorf("o roteador não restaurou o .backup: %s", strings.TrimSpace(out))
}

// ResetApply zera o roteador e aplica o script name no boot; a conexão cai em seguida.
func (r *Router) ResetApply(name string) error {
	out, err := r.run("/system reset-configuration no-defaults=yes skip-backup=yes run-after-reset=" + quote(name))
	if err != nil && strings.Contains(err.Error(), "not enough permissions") {
		return errors.New("o usuário não tem permissão para zerar o roteador (precisa das políticas reboot, write e policy): informe, para esta restauração, um usuário do grupo full, como o admin")
	}
	if err != nil && !isDrop(err) {
		return fmt.Errorf("o roteador recusou zerar a configuração: %w", err)
	}
	if low := strings.ToLower(out); strings.Contains(low, "failure") || strings.Contains(low, "error") {
		return fmt.Errorf("o roteador não zerou a configuração: %s", strings.TrimSpace(out))
	}
	return nil
}

// Import executa um .rsc no roteador (que deve estar sem configuração: o /import para no primeiro item repetido).
func (r *Router) Import(name string) error {
	out, err := r.run("/import file-name=" + quote(name))
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), "o roteador recusou o comando: ")
		if strings.Contains(msg, "Script Error") || strings.Contains(msg, "failure") {
			return fmt.Errorf("o /import parou com erro (o roteador já tinha configuração? use \"zerar e aplicar\"): %s", msg)
		}
		return fmt.Errorf("o roteador não aplicou o script: %w", err)
	}
	if strings.Contains(out, "executed successfully") {
		return nil
	}
	line := strings.TrimSpace(out)
	if i := strings.LastIndex(line, "\n"); i >= 0 && len(line) > 400 {
		line = line[i+1:]
	}
	return fmt.Errorf("o /import parou com erro (o roteador já tinha configuração? use \"zerar e aplicar\"): %s", line)
}

// UserGroup devolve o grupo do usuário (para recriá-lo depois de zerar o roteador).
func (r *Router) UserGroup(user string) string {
	return r.get(`[/user get [find name=` + quote(user) + `] group]`)
}

// isDrop diz se o erro é a conexão caindo (o roteador reiniciando no meio do comando).
func isDrop(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return errors.Is(err, io.EOF) || strings.Contains(s, "EOF") || strings.Contains(s, "closed") || strings.Contains(s, "reset by peer") ||
		strings.Contains(s, "wait: remote command exited without exit status")
}

// ScriptLogTag marca no log do roteador os comandos do export que falharam na restauração.
const ScriptLogTag = "coruja-restaurar"

// exportCommands devolve os comandos de um /export, cada um com o caminho do menu (ex.: "/ip address add ..."), já
// juntando as linhas quebradas ("\" no fim e 4 espaços na seguinte).
func exportCommands(export []byte) []string {
	text := strings.ReplaceAll(string(export), "\r\n", "\n")
	var out []string
	menu := ""
	var cur strings.Builder
	flush := func() {
		line := strings.TrimSpace(cur.String())
		cur.Reset()
		if line == "" || strings.HasPrefix(line, "#") {
			return
		}
		if strings.HasPrefix(line, "/") {
			if !hasVerb(line) { // só o menu (ex.: "/ip address"): vale para as próximas linhas
				menu = line
				return
			}
			out = append(out, line)
			return
		}
		if strings.HasPrefix(line, ":") { // comando de script solto (ex.: :delay)
			out = append(out, line)
			return
		}
		out = append(out, menu+" "+line)
	}
	for _, ln := range strings.Split(text, "\n") {
		if cur.Len() > 0 {
			ln = strings.TrimPrefix(ln, "    ")
		}
		if strings.HasSuffix(ln, "\\") {
			cur.WriteString(strings.TrimSuffix(ln, "\\"))
			continue
		}
		cur.WriteString(ln)
		flush()
	}
	flush()
	return out
}

var exportVerbs = map[string]bool{"add": true, "set": true, "remove": true, "enable": true, "disable": true, "unset": true, "move": true, "comment": true}

// hasVerb diz se uma linha "/menu ..." já traz o comando (ex.: "/system identity set name=x").
func hasVerb(line string) bool {
	for _, w := range strings.Fields(line) {
		if exportVerbs[w] {
			return true
		}
	}
	return false
}

// logSafe resume um comando para a mensagem do log (sem aspas nem $, que o script interpretaria).
func logSafe(cmd string) string {
	r := strings.NewReplacer(`"`, "'", `\`, "/", "$", "S", "?", ".", "\r", " ", "\n", " ")
	s := r.Replace(cmd)
	if len(s) > 120 {
		s = s[:120] + "..."
	}
	return s
}

// ScriptFailures lê no log do roteador os comandos do export que falharam na restauração.
func (r *Router) ScriptFailures() []string {
	out, _ := r.run(`:foreach i in=[/log find where message~"` + ScriptLogTag + `"] do={ :put [/log get $i message] }`)
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, strings.TrimPrefix(l, ScriptLogTag+": "))
		}
	}
	return lines
}

// ScriptDone espera o script do "zerar e aplicar" terminar (ele apaga o próprio arquivo na última linha). Se não
// terminar até limit, devolve as últimas mensagens de erro de script do log do roteador.
func (r *Router) ScriptDone(ctx context.Context, name string, limit time.Duration) error {
	end := time.Now().Add(limit)
	for time.Now().Before(end) {
		out, err := r.run(`:put [:len [/file find where name=` + quote(name) + `]]`)
		if err == nil && strings.TrimSpace(out) == "0" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	log, _ := r.run(`:foreach i in=[/log find where topics~"script" and topics~"error" and message~"` + ScriptLogTag + `|run-after-reset|line"] do={ :put [/log get $i message] }`)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	msg := strings.TrimSpace(strings.Join(lines, " | "))
	if msg == "" {
		msg = "sem mensagem de erro no log do roteador"
	}
	return fmt.Errorf("o script de restauração não terminou em %s (parou no meio?): %s", limit.Round(time.Second), msg)
}

// AccessScript monta o script do "zerar e aplicar" (o run-after-reset). Ele é mínimo e só ASCII de propósito: o RouterOS
// analisa o arquivo inteiro antes de rodar, e um erro de sintaxe impediria tudo, inclusive recriar o acesso. Então ele
// recria o usuário do Coruja (com a senha ou a chave do job) no grupo full, aplica o export (outro arquivo, montado por
// ExportScript) com /import, devolve o usuário ao grupo original e, no fim, apaga os dois arquivos (o sinal de fim que
// ScriptDone espera). Se o export falhar por inteiro, o acesso continua garantido e o erro vai para o log.
func AccessScript(c Config, group, pubKeyFile, exportFile, self string, extra ...Config) []byte {
	var b strings.Builder
	nl := "\r\n"
	b.WriteString("# Coruja Backup: restauracao (zerar e aplicar)" + nl)
	b.WriteString(":delay 10s" + nl) // as interfaces podem ainda não existir no boot
	u := quote(c.User)
	if c.Password != "" {
		b.WriteString(`:do { /user add name=` + u + ` group=full password=` + quote(c.Password) + ` } on-error={ :do { /user set [find name=` + u + `] group=full password=` + quote(c.Password) + ` } on-error={} }` + nl)
	} else {
		b.WriteString(`:do { /user add name=` + u + ` group=full } on-error={}` + nl)
	}
	for _, x := range extra { // quem fez a restauração (ex.: o admin informado), se for outro usuário com senha
		if x.User == "" || x.User == c.User || x.Password == "" {
			continue
		}
		xu := quote(x.User)
		b.WriteString(`:do { /user add name=` + xu + ` group=full password=` + quote(x.Password) + ` } on-error={ :do { /user set [find name=` + xu + `] password=` + quote(x.Password) + ` } on-error={} }` + nl)
	}
	if pubKeyFile != "" {
		b.WriteString(`:do { /user ssh-keys import public-key-file=` + quote(pubKeyFile) + ` user=` + u + ` } on-error={}` + nl)
	}
	b.WriteString(`:do { /import file-name=` + quote(exportFile) + ` } on-error={ :log error "` + ScriptLogTag + `: o export nao foi aplicado (erro de sintaxe no arquivo?)" }` + nl)
	if group != "" && group != "full" {
		b.WriteString(`:do { /user set [find name=` + u + `] group=` + quote(group) + ` } on-error={}` + nl)
	}
	b.WriteString(`:do { /file remove [find where name=` + quote(exportFile) + `] } on-error={}` + nl)
	b.WriteString(`:do { /file remove [find where name=` + quote(self) + `] } on-error={}` + nl)
	return []byte(b.String())
}

// ExportScript monta o arquivo do export para o "zerar e aplicar": cada comando num :do/on-error, então um que falhe
// (ex.: algo que o modelo novo não tem) vai para o log e o resto segue.
func ExportScript(export []byte) []byte {
	var b strings.Builder
	nl := "\r\n"
	for i, cmd := range exportCommands(export) {
		b.WriteString(`:do { ` + cmd + ` } on-error={ :log warning "` + ScriptLogTag + `: comando ` + fmt.Sprint(i+1) + ` falhou: ` + logSafe(cmd) + `" }` + nl)
	}
	return []byte(b.String())
}

// PublicKey devolve a chave pública (formato authorized_keys) da chave privada do job.
func PublicKey(private string) ([]byte, error) {
	s, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		return nil, errors.New("chave privada inválida")
	}
	return ssh.MarshalAuthorizedKey(s.PublicKey()), nil
}

// WaitBack espera o roteador reiniciar e aceitar conexões de novo (até limit) com algum dos acessos, e lê a
// identificação. A chave SSH vista é aceita (num equipamento zerado ela pode ser nova) e devolvida em Info.HostKey.
func WaitBack(ctx context.Context, limit time.Duration, tick func(elapsed time.Duration), cfgs ...Config) (Info, error) {
	start := time.Now()
	select { // o roteador leva alguns segundos para desligar: não conecta no que ainda está saindo do ar
	case <-ctx.Done():
		return Info{}, ctx.Err()
	case <-time.After(15 * time.Second):
	}
	var last error
	for time.Since(start) < limit {
		if tick != nil {
			tick(time.Since(start))
		}
		for _, c := range cfgs { // o primeiro acesso que entrar (a chave do equipamento pode ter mudado: aceita a vista)
			c.HostKey = ""
			dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			r, err := Dial(dctx, c)
			if err == nil {
				info, ierr := r.Info()
				r.Close()
				cancel()
				if ierr == nil {
					return info, nil
				}
				err = ierr
			} else {
				cancel()
			}
			last = err
		}
		select {
		case <-ctx.Done():
			return Info{}, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return Info{}, fmt.Errorf("o roteador não voltou em %s: %v", limit.Round(time.Second), last)
}
