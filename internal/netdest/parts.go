package netdest

// Storage de rede em três partes (0.0.39): o EQUIPAMENTO (o NAS ou servidor: tipo, endereço, porta e o que é do servidor),
// os ACESSOS (as credenciais; cada usuário enxerga e grava em compartilhamentos diferentes) e o LOCAL (compartilhamento
// SMB ou exportação NFS, mais a pasta base), que fica no job. O agente continua recebendo um Config completo: quem junta
// as partes é o Server (Join), então nada muda no backup, na retenção nem na restauração.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/nfs3"
	smb2 "github.com/cloudsoda/go-smb2"
)

// Access são as credenciais de um acesso ao equipamento.
type Access struct {
	User       string `json:"user,omitempty"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"` // SFTP
	Domain     string `json:"domain,omitempty"`      // SMB
	UID        *int   `json:"uid,omitempty"`         // NFS
	GID        *int   `json:"gid,omitempty"`         // NFS
	// Folder é a pasta deste acesso no SFTP (0.0.55), escolhida e testada com o usuário dele: a pasta base dos jobs
	// fica dentro dela. Vazia = a pasta inicial do usuário.
	Folder string `json:"folder,omitempty"`
}

// Location é onde, dentro do equipamento, um job grava: o compartilhamento SMB ou a exportação NFS, e a pasta base.
type Location struct {
	Share string `json:"share,omitempty"` // SMB: compartilhamento; NFS: exportação
	Base  string `json:"base,omitempty"`  // pasta base (no SFTP, começando por "/", é absoluta no servidor)
}

// HasLocation diz se o tipo grava num compartilhamento (SMB) ou exportação (NFS) escolhido no job.
func HasLocation(typ string) bool { return typ == TypeSMB || typ == TypeNFS || typ == TypeS3 }

// UsesAccesses diz se o tipo tem acessos (credenciais separadas do equipamento). A pasta local não tem.
func UsesAccesses(typ string) bool { return Is(typ) && typ != TypeLocal }

// Split separa uma configuração completa nas três partes.
func (c Config) Split() (equip Config, acc Access, loc Location) {
	equip = c
	acc = Access{User: c.User, Password: c.Password, PrivateKey: c.PrivateKey, Domain: c.Domain, UID: c.UID, GID: c.GID}
	equip.User, equip.Password, equip.PrivateKey, equip.Domain, equip.UID, equip.GID = "", "", "", "", nil, nil
	if c.Type != TypeLocal {
		loc.Base = c.BasePath
		equip.BasePath = ""
		switch c.Type {
		case TypeSMB:
			loc.Share = c.Share
		case TypeNFS:
			loc.Share = c.Export
		case TypeS3:
			loc.Share = c.Bucket
		}
		equip.Share, equip.Export, equip.Bucket = "", "", ""
	}
	return equip, acc, loc
}

// Join monta a configuração completa que o agente usa. A pasta local não tem acesso nem local: vale o equipamento.
func Join(equip Config, acc Access, loc Location) Config {
	c := equip
	if c.Type == TypeLocal {
		return c
	}
	c.User, c.Password, c.PrivateKey, c.Domain, c.UID, c.GID = acc.User, acc.Password, acc.PrivateKey, acc.Domain, acc.UID, acc.GID
	c.BasePath, c.Share, c.Export = loc.Base, "", ""
	if c.Type == TypeSFTP {
		folder := acc.Folder
		if folder == "" {
			folder = equip.BasePath // storage da 0.0.54, com a pasta no equipamento (convertido ao iniciar o Server)
		}
		c.BasePath = JoinBase(folder, loc.Base)
	}
	switch c.Type {
	case TypeSMB:
		c.Share = loc.Share
	case TypeNFS:
		c.Export = loc.Share
	case TypeS3:
		c.Bucket = loc.Share
	}
	return c
}

// JoinBase junta a pasta do acesso (SFTP, escolhida no cadastro) com a pasta base do job: a do job fica dentro da do
// acesso, a menos que comece com "/" (caminho absoluto no servidor, como antes da pasta do acesso existir).
func JoinBase(storage, job string) string {
	storage, job = strings.TrimSpace(storage), strings.TrimSpace(job)
	if storage == "" || strings.HasPrefix(job, "/") {
		return job
	}
	if strings.Trim(job, "/") == "" {
		return storage
	}
	return path.Join(storage, job)
}

// FolderLabel mostra a pasta do acesso SFTP: absoluta como está, relativa a partir da pasta do usuário (~).
func FolderLabel(base string) string {
	switch {
	case base == "":
		return "~"
	case strings.HasPrefix(base, "/"):
		return base
	}
	return "~/" + base
}

// EquipmentLabel é o resumo do equipamento (sem usuário).
func (c Config) EquipmentLabel() string {
	switch c.Type {
	case TypeLocal:
		return c.Label()
	case TypeSMB:
		return "//" + c.Host
	case TypeNFS:
		if c.Port != 0 {
			return fmt.Sprintf("%s (NFS, porta %d)", c.Host, c.Port)
		}
		return c.Host + " (NFS)"
	case TypeS3:
		if c.Host == "" {
			return "Amazon S3 (AWS)"
		}
		return c.Host + " (S3)"
	}
	return c.Host + ":" + strconv.Itoa(c.Port)
}

// Summary é o resumo de um acesso (sem segredos), para a lista de acessos do storage.
func (a Access) Summary(typ string) string {
	if typ == TypeNFS {
		uid, gid := 0, 0
		if a.UID != nil {
			uid = *a.UID
		}
		if a.GID != nil {
			gid = *a.GID
		}
		return fmt.Sprintf("UID %d, GID %d", uid, gid)
	}
	u := a.User
	if typ == TypeS3 && len(u) > 8 { // a chave não é segredo, mas não precisa aparecer inteira
		return u[:4] + "…" + u[len(u)-4:]
	}
	if typ == TypeSMB && a.Domain != "" {
		u = a.Domain + `\` + u
	}
	if typ == TypeSFTP && a.PrivateKey != "" {
		u += " (chave)"
	}
	if typ == TypeSFTP && a.Folder != "" {
		u += " › " + FolderLabel(a.Folder)
	}
	return u
}

// Same diz se dois acessos têm as mesmas credenciais.
func (a Access) Same(b Access) bool {
	eq := func(x, y *int) bool { return (x == nil && y == nil) || (x != nil && y != nil && *x == *y) }
	return a.User == b.User && a.Password == b.Password && a.PrivateKey == b.PrivateKey && a.Domain == b.Domain && a.Folder == b.Folder && eq(a.UID, b.UID) && eq(a.GID, b.GID)
}

// AccessResult é o resultado do teste de um acesso: o login funcionou e estes são os compartilhamentos (SMB) ou as
// exportações (NFS) que ele enxerga.
type AccessResult struct {
	HostKey string   `json:"host_key,omitempty"` // SFTP: impressão digital vista
	Detail  string   `json:"detail"`
	Shares  []string `json:"shares,omitempty"`
}

// TestAccess confere o equipamento com um acesso, sem precisar do compartilhamento: no SMB entra e lista os
// compartilhamentos; no NFS lista as exportações; no SFTP e no FTP entra e lista a pasta inicial.
func TestAccess(ctx context.Context, c Config, env Env) (AccessResult, error) {
	var out AccessResult
	switch c.Type {
	case TypeSMB:
		shares, err := smbShares(ctx, c)
		if err != nil {
			return out, err
		}
		out.Shares = shares
		out.Detail = fmt.Sprintf("login aceito; o servidor listou %d compartilhamento(s)", len(shares))
		return out, nil
	case TypeNFS:
		ex, err := nfs3.Exports(ctx, c.Host, c.Port)
		if err != nil {
			return out, err
		}
		slices.Sort(ex)
		out.Shares = slices.Compact(ex)
		out.Detail = fmt.Sprintf("servidor respondeu; %d exportação(ões)", len(out.Shares))
		return out, nil
	case TypeS3:
		return testS3Access(ctx, c)
	case TypeSFTP, TypeFTP:
		c.BasePath = ""
		conn, seen, err := Dial(ctx, c, env)
		out.HostKey = seen
		if err != nil {
			return out, err
		}
		defer conn.Close()
		dirs, err := conn.Dirs("")
		if err != nil {
			return out, fmt.Errorf("login aceito, mas não foi possível listar a pasta inicial: %w", err)
		}
		out.Detail = fmt.Sprintf("login aceito; %d pasta(s) na pasta inicial", len(dirs))
		return out, nil
	}
	return out, errors.New("este tipo de storage não tem acessos")
}

// smbShares entra no servidor SMB e lista os compartilhamentos de disco (impressoras, IPC$ e os administrativos, como C$,
// ficam de fora).
func smbShares(ctx context.Context, c Config) ([]string, error) {
	d := &smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: c.User, Password: c.Password, Domain: c.Domain}}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	nd := net.Dialer{}
	raw, err := nd.DialContext(dctx, "tcp", c.address())
	if err != nil {
		return nil, fmt.Errorf("não foi possível conectar em %s: %w", c.address(), err)
	}
	defer raw.Close()
	sess, err := d.DialConn(dctx, raw, c.address())
	if err != nil {
		return nil, fmt.Errorf("o servidor SMB recusou a conexão ou o login: %w", err)
	}
	defer func() { _ = sess.Logoff() }()
	shares, err := sess.WithContext(ctx).ListShares()
	if err != nil {
		return nil, fmt.Errorf("login aceito, mas o servidor não deixou listar os compartilhamentos (digite o nome no job): %w", err)
	}
	out := []string{}
	for _, sh := range shares {
		n := sh.Name
		if sh.Type() == smb2.ShareTypeDiskTree && !sh.IsSpecial() && n != "" && !strings.HasSuffix(n, "$") && shareRE.MatchString(n) {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return slices.Compact(out), nil
}
