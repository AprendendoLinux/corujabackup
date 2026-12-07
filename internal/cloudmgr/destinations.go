package cloudmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// Destinos de rede (SFTP, FTP, SMB, NFS, pasta local) são guardados junto das contas de nuvem, com a configuração cifrada,
// mas quem os opera é o agente: o Server não os alcança necessariamente e não fala esses protocolos.
//
// Desde a 0.0.39 o storage de rede é o EQUIPAMENTO (endereço, porta e o que é do servidor); as credenciais ficam nos
// ACESSOS (vários por equipamento) e o compartilhamento/exportação e a pasta base ficam no job. JobDest junta tudo.

// ErrAgentDestination: a operação pedida só pode ser feita pelo agente.
var ErrAgentDestination = errors.New("este destino é operado pelo agente (não há acesso a partir do Server)")

// ErrAccessInUse: o acesso ainda é usado por algum job.
var ErrAccessInUse = errors.New("há jobs usando este acesso; troque o acesso deles antes de excluí-lo")

// CreateDestination guarda um storage já testado por um agente. Na pasta local, acc é ignorado e accessID volta 0.
func (m *Manager) CreateDestination(ctx context.Context, name string, equip netdest.Config, accessLabel string, acc netdest.Access) (id, accessID int64, err error) {
	if !netdest.UsesAccesses(equip.Type) {
		if err := equip.Normalize(); err != nil {
			return 0, 0, err
		}
		sealed, err := m.sealJSON(equip)
		if err != nil {
			return 0, 0, err
		}
		id, err := m.Store.CreateCloud(ctx, name, equip.Type, sealed, "")
		if err != nil {
			return 0, 0, err
		}
		if err := m.Store.SetCloudTokens(ctx, id, "", equip.Label()); err != nil {
			return id, 0, err
		}
		return id, 0, m.Store.SetCloudConfig(ctx, id, sealed, equip.Label())
	}
	full := netdest.Join(equip, acc, netdest.Location{})
	if err := full.NormalizeNoLocation(); err != nil {
		return 0, 0, err
	}
	if full.Type == netdest.TypeSFTP && full.HostKey == "" {
		return 0, 0, errors.New("teste o storage antes de salvar: a impressão digital do servidor SFTP precisa ser confirmada")
	}
	eq, a, _ := full.Split()
	if eq.Type == netdest.TypeSFTP {
		a.Folder = full.BasePath // a pasta do acesso, escolhida e testada no cadastro: a dos jobs fica dentro dela
	}
	sealedEq, err := m.sealJSON(eq)
	if err != nil {
		return 0, 0, err
	}
	sealedAcc, err := m.sealJSON(a)
	if err != nil {
		return 0, 0, err
	}
	if id, err = m.Store.CreateCloud(ctx, name, eq.Type, sealedEq, ""); err != nil {
		return 0, 0, err
	}
	if err := m.Store.SetCloudTokens(ctx, id, "", eq.EquipmentLabel()); err != nil {
		return id, 0, err
	}
	if err := m.Store.SetCloudConfig(ctx, id, sealedEq, eq.EquipmentLabel()); err != nil {
		return id, 0, err
	}
	accessID, err = m.Store.CreateAccess(ctx, id, accessLabel, a.Summary(eq.Type), sealedAcc)
	return id, accessID, err
}

// DestConfig devolve a configuração do storage de rede (o equipamento, sem credenciais nem local); (nil, nil) se a conta
// for uma nuvem.
func (m *Manager) DestConfig(ctx context.Context, id int64) (*netdest.Config, error) {
	a, err := m.Store.GetCloud(ctx, id)
	if err != nil {
		return nil, err
	}
	if !netdest.Is(a.Type) {
		return nil, nil
	}
	var c netdest.Config
	if err := m.openJSON(a.Config, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// AccessCreds devolve um acesso e as credenciais dele.
func (m *Manager) AccessCreds(ctx context.Context, accessID int64) (*store.DestAccess, netdest.Access, error) {
	var acc netdest.Access
	a, err := m.Store.GetAccess(ctx, accessID)
	if err != nil {
		return nil, acc, err
	}
	return a, acc, m.openJSON(a.Config, &acc)
}

// Compose monta a configuração completa de um storage de rede com um acesso e um local. accessID 0 = o único acesso do
// storage (com mais de um, é preciso escolher). Na pasta local vale só o equipamento.
func (m *Manager) Compose(ctx context.Context, accountID, accessID int64, loc netdest.Location) (*netdest.Config, error) {
	eq, err := m.DestConfig(ctx, accountID)
	if err != nil || eq == nil {
		return eq, err
	}
	if !netdest.UsesAccesses(eq.Type) {
		return eq, nil
	}
	if accessID == 0 {
		list, err := m.Store.ListAccesses(ctx, accountID)
		if err != nil {
			return nil, err
		}
		switch len(list) {
		case 0:
			return eq, nil // storage antigo que não pôde ser convertido: a configuração ainda está completa
		case 1:
			accessID = list[0].ID
		default:
			return nil, errors.New("este storage tem mais de um acesso: escolha qual o job usa")
		}
	}
	a, cred, err := m.AccessCreds(ctx, accessID)
	if err != nil {
		return nil, errors.New("acesso do storage não encontrado")
	}
	if a.AccountID != accountID {
		return nil, errors.New("o acesso escolhido não é deste storage")
	}
	c := netdest.Join(*eq, cred, loc)
	return &c, nil
}

// JobDest é a configuração completa do storage de rede de um job; (nil, nil) se o job não usa storage de rede.
func (m *Manager) JobDest(ctx context.Context, j store.Job) (*netdest.Config, error) {
	if j.CloudAccountID == nil {
		return nil, nil
	}
	var acc int64
	if j.DestAccessID != nil {
		acc = *j.DestAccessID
	}
	return m.Compose(ctx, *j.CloudAccountID, acc, netdest.Location{Share: j.DestShare, Base: j.DestBase})
}

// AddAccess acrescenta um acesso (já testado) a um storage de rede.
func (m *Manager) AddAccess(ctx context.Context, accountID int64, label string, acc netdest.Access) (int64, error) {
	eq, err := m.DestConfig(ctx, accountID)
	if err != nil || eq == nil || !netdest.UsesAccesses(eq.Type) {
		return 0, errors.New("este storage não tem acessos")
	}
	_, a, err := m.normalizeAccess(*eq, acc)
	if err != nil {
		return 0, err
	}
	sealed, err := m.sealJSON(a)
	if err != nil {
		return 0, err
	}
	return m.Store.CreateAccess(ctx, accountID, label, a.Summary(eq.Type), sealed)
}

// UpdateAccess troca o rótulo e, se acc não for nil, as credenciais de um acesso. Senha e chave vazias mantêm as atuais.
func (m *Manager) UpdateAccess(ctx context.Context, accessID int64, label string, acc *netdest.Access) error {
	cur, old, err := m.AccessCreds(ctx, accessID)
	if err != nil {
		return err
	}
	eq, err := m.DestConfig(ctx, cur.AccountID)
	if err != nil || eq == nil {
		return errors.New("storage não encontrado")
	}
	next := old
	if acc != nil {
		next = *acc
		if next.Password == "" && next.PrivateKey == "" && next.User == old.User && next.Domain == old.Domain {
			next.Password, next.PrivateKey = old.Password, old.PrivateKey
		}
	}
	_, a, err := m.normalizeAccess(*eq, next)
	if err != nil {
		return err
	}
	sealed, err := m.sealJSON(a)
	if err != nil {
		return err
	}
	return m.Store.UpdateAccess(ctx, accessID, label, a.Summary(eq.Type), sealed)
}

// MergedAccess é o acesso com as credenciais que valeriam numa edição (senha vazia = a atual), para o teste.
func (m *Manager) MergedAccess(ctx context.Context, accessID int64, acc netdest.Access) (netdest.Access, error) {
	_, old, err := m.AccessCreds(ctx, accessID)
	if err != nil {
		return acc, err
	}
	if acc.Password == "" && acc.PrivateKey == "" && acc.User == old.User && acc.Domain == old.Domain {
		acc.Password, acc.PrivateKey = old.Password, old.PrivateKey
	}
	return acc, nil
}

// DeleteAccess apaga um acesso que nenhum job usa (o último acesso do storage fica: sem ele o storage não funciona).
func (m *Manager) DeleteAccess(ctx context.Context, accessID int64) error {
	a, err := m.Store.GetAccess(ctx, accessID)
	if err != nil {
		return err
	}
	if a.Jobs > 0 {
		return ErrAccessInUse
	}
	list, err := m.Store.ListAccesses(ctx, a.AccountID)
	if err != nil {
		return err
	}
	if len(list) <= 1 {
		return errors.New("este é o único acesso do storage: cadastre outro antes de excluí-lo (ou exclua o storage)")
	}
	return m.Store.DeleteAccess(ctx, accessID)
}

func (m *Manager) normalizeAccess(eq netdest.Config, acc netdest.Access) (netdest.Config, netdest.Access, error) {
	full := netdest.Join(eq, acc, netdest.Location{})
	if err := full.NormalizeNoLocation(); err != nil {
		return full, acc, err
	}
	_, a, _ := full.Split()
	if eq.Type == netdest.TypeSFTP {
		a.Folder = full.BasePath
	}
	return full, a, nil
}

// MoveSFTPFolders passa a pasta dos storages SFTP da 0.0.54 (guardada no equipamento) para os acessos que ainda não têm
// pasta, e tira a pasta do equipamento (0.0.55: cada acesso tem a sua). O caminho final de cada job fica idêntico.
func (m *Manager) MoveSFTPFolders(ctx context.Context) (int, error) {
	list, err := m.Store.ListClouds(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, acc := range list {
		if acc.Type != netdest.TypeSFTP {
			continue
		}
		eq, err := m.DestConfig(ctx, acc.ID)
		if err != nil || eq == nil || eq.BasePath == "" {
			continue
		}
		accesses, err := m.Store.ListAccesses(ctx, acc.ID)
		if err != nil {
			return n, err
		}
		for _, da := range accesses {
			_, cred, err := m.AccessCreds(ctx, da.ID)
			if err != nil {
				return n, fmt.Errorf("acesso %q do storage %q: %w", da.Label, acc.Name, err)
			}
			if cred.Folder != "" {
				continue
			}
			cred.Folder = eq.BasePath
			sealed, err := m.sealJSON(cred)
			if err != nil {
				return n, err
			}
			if err := m.Store.UpdateAccess(ctx, da.ID, da.Label, cred.Summary(eq.Type), sealed); err != nil {
				return n, err
			}
		}
		folder := eq.BasePath
		eq.BasePath = ""
		sealedEq, err := m.sealJSON(*eq)
		if err != nil {
			return n, err
		}
		if err := m.Store.SetCloudConfig(ctx, acc.ID, sealedEq, eq.EquipmentLabel()); err != nil {
			return n, err
		}
		m.Invalidate(acc.ID)
		slog.Info("pasta do storage SFTP passada para os acessos", "storage", acc.Name, "pasta", folder, "acessos", len(accesses))
		n++
	}
	return n, nil
}

func (m *Manager) sealJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return m.Box.Seal(string(b))
}

func (m *Manager) openJSON(sealed string, v any) error {
	plain, err := m.Box.Open(sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(plain), v)
}

var labelBad = regexp.MustCompile(`[^\p{L}\p{N} ._-]+`)

// accessLabel sugere o rótulo de um acesso convertido: o usuário (ou UID/GID no NFS).
func accessLabel(typ string, a netdest.Access) string {
	l := a.User
	if typ == netdest.TypeNFS {
		l = "root"
		if a.UID != nil && *a.UID != 0 {
			l = fmt.Sprintf("UID %d", *a.UID)
		}
	}
	l = strings.Trim(labelBad.ReplaceAllString(l, "-"), " -")
	if len([]rune(l)) < 2 {
		l = "acesso"
	}
	if r := []rune(l); len(r) > 90 {
		l = string(r[:90])
	}
	return l
}

// ConvertLegacyDestinations converte os storages de rede do formato antigo (um storage por compartilhamento, com tudo
// junto): os do mesmo equipamento (tipo, endereço, porta e demais opções do servidor) viram um só, credenciais iguais
// viram um acesso só, e o compartilhamento e a pasta base vão para os jobs. O caminho final de cada job fica idêntico.
// Roda ao iniciar o Server; um storage que não puder ser lido fica como está (e continua funcionando).
func (m *Manager) ConvertLegacyDestinations(ctx context.Context) (converted, groups int, err error) {
	legacy, err := m.Store.LegacyDestinations(ctx, []string{netdest.TypeSFTP, netdest.TypeFTP, netdest.TypeSMB, netdest.TypeNFS})
	if err != nil || len(legacy) == 0 {
		return 0, 0, err
	}
	type item struct {
		d   store.LegacyDest
		acc netdest.Access
		loc netdest.Location
	}
	var order []string
	byKey := map[string][]item{}
	equipOf := map[string]netdest.Config{}
	for _, d := range legacy {
		var c netdest.Config
		if err := m.openJSON(d.Config, &c); err != nil {
			slog.Error("storage de rede não convertido (configuração ilegível)", "storage", d.Name, "erro", err.Error())
			continue
		}
		c.Type = d.Type
		eq, acc, loc := c.Split()
		k := eq
		k.Host = strings.ToLower(k.Host)
		kb, _ := json.Marshal(k)
		key := string(kb)
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
			equipOf[key] = eq
		}
		byKey[key] = append(byKey[key], item{d, acc, loc})
	}
	for _, key := range order {
		items, eq := byKey[key], equipOf[key]
		var accs []netdest.Access
		var conv []store.ConvertedAccess
		used := map[string]bool{}
		var jobs []store.ConvertedJob
		for _, it := range items {
			idx := -1
			for i, a := range accs {
				if a.Same(it.acc) {
					idx = i
					break
				}
			}
			if idx < 0 {
				sealed, err := m.sealJSON(it.acc)
				if err != nil {
					return converted, groups, err
				}
				label := accessLabel(eq.Type, it.acc)
				for n := 2; used[strings.ToLower(label)]; n++ {
					label = fmt.Sprintf("%s %d", accessLabel(eq.Type, it.acc), n)
				}
				used[strings.ToLower(label)] = true
				accs = append(accs, it.acc)
				conv = append(conv, store.ConvertedAccess{Label: label, Summary: it.acc.Summary(eq.Type), Sealed: sealed})
				idx = len(accs) - 1
			}
			jobs = append(jobs, store.ConvertedJob{OldID: it.d.ID, AccessIndex: idx, Share: it.loc.Share, Base: it.loc.Base})
		}
		sealedEq, err := m.sealJSON(eq)
		if err != nil {
			return converted, groups, err
		}
		keep := items[0].d
		if err := m.Store.ConvertDestGroup(ctx, keep.ID, sealedEq, eq.EquipmentLabel(), conv, jobs); err != nil {
			return converted, groups, fmt.Errorf("conversão do storage %q: %w", keep.Name, err)
		}
		for _, it := range items[1:] {
			m.Invalidate(it.d.ID)
		}
		names := make([]string, len(items))
		for i, it := range items {
			names[i] = it.d.Name
		}
		slog.Info("storage de rede convertido para equipamento + acessos", "storage", keep.Name, "juntou", strings.Join(names, ", "), "acessos", len(conv))
		converted += len(items)
		groups++
	}
	return converted, groups, nil
}
