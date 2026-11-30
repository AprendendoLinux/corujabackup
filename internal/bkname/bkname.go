// Package bkname define o nome dos arquivos de backup e a retenção por cadeia.
//
// Nomes (0.0.36): <agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs.tar.gz (full), com _inc (incremental) ou _manual (full pedido à
// mão) antes da extensão; o backup em pasta é o mesmo nome, sem extensão. Ex.: clubenaval337_site_2026-11-28_17h-30m-05s.
// O prefixo do job é <agente>_<job> (Prefix). Nomes antigos (até 0.0.35, e de agentes que ainda não recebem o prefixo do
// Server): <job>-AAAAMMDD-HHMMSS[-inc|-manual][.tar.gz]. Os dois continuam reconhecidos: o slug nunca tem "_", então o
// prefixo antigo do mesmo job é o que vem depois do primeiro "_" do prefixo novo, e as cadeias e a retenção juntam os dois
// formatos pelo carimbo (normalizado para AAAAMMDD-HHMMSS).
//
// Uma cadeia é um full seguido dos incrementais feitos depois dele; restaurar um incremental exige o full e todos os
// incrementais anteriores da mesma cadeia. Por isso a retenção apaga cadeias inteiras (nunca um pedaço do meio) e nunca
// a mais recente.
package bkname

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/slug"
)

// IncSuffix e ManualSuffix marcam, no nome novo, um backup incremental e um full pedido à mão ("Executar agora › Full").
// O full manual, para a restauração, é um full como outro qualquer (abre uma cadeia); para a retenção ele entra na semana
// do full agendado anterior, para "manter N semanas" continuar valendo N semanas de calendário.
const (
	IncSuffix    = "_inc"
	ManualSuffix = "_manual"
)

// sufixos do formato antigo
const (
	legacyInc    = "-inc"
	legacyManual = "-manual"
)

// Tipos de backup pelo nome.
const (
	KindFull   = "full"
	KindInc    = "incremental"
	KindManual = "manual" // full manual
)

const (
	stampLayout  = "2006-01-02_15h-04m-05s" // carimbo do nome novo
	legacyLayout = "20060102-150405"        // carimbo do nome antigo (e a forma normalizada devolvida por Parse)
)

// Prefix é o prefixo dos arquivos de um job: <agente>_<job>, os dois pelo slug (minúsculas, sem acentos, só letras,
// números e hífens). Ex.: Prefix("ClubeNaval337", "Site") = "clubenaval337_site".
func Prefix(agent, job string) string { return slug.Of(agent) + "_" + slug.Of(job) }

// Any reconhece qualquer nome de backup (de qualquer job, nos dois formatos): um .tar.gz ou uma pasta (backup em pasta).
var Any = regexp.MustCompile(`^([a-z0-9-]+_[a-z0-9-]+_\d{4}-\d{2}-\d{2}_\d{2}h-\d{2}m-\d{2}s(_inc|_manual)?|[a-z0-9-]+-\d{8}-\d{6}(-inc|-manual)?)(\.tar\.gz)?$`)

var (
	tailNew    = regexp.MustCompile(`^_(\d{4}-\d{2}-\d{2}_\d{2}h-\d{2}m-\d{2}s)(_inc|_manual)?(\.tar\.gz)?$`)
	tailLegacy = regexp.MustCompile(`^-(\d{8}-\d{6})(-inc|-manual)?(\.tar\.gz)?$`)
)

// isNew diz se o prefixo é do formato novo (<agente>_<job>).
func isNew(prefix string) bool { return strings.Contains(prefix, "_") }

// legacyOf é o prefixo antigo do mesmo job ("agente_site" -> "site"); um prefixo antigo é ele mesmo.
func legacyOf(prefix string) string {
	if i := strings.Index(prefix, "_"); i >= 0 {
		return prefix[i+1:]
	}
	return prefix
}

func stamp(prefix string, t time.Time) string {
	if isNew(prefix) {
		return prefix + "_" + t.Format(stampLayout)
	}
	return prefix + "-" + t.Format(legacyLayout)
}

// DirName monta o nome da pasta de um backup em pasta (cada uma completa: não há cadeia entre elas).
func DirName(prefix string, t time.Time) string { return stamp(prefix, t) }

// IsDir diz se o nome é de um backup em pasta (e não de um .tar.gz).
func IsDir(name string) bool { return Any.MatchString(name) && !strings.HasSuffix(name, ".tar.gz") }

// Name monta o nome de um backup.
func Name(prefix string, t time.Time, incremental bool) string {
	if incremental {
		return NameKind(prefix, t, KindInc)
	}
	return NameKind(prefix, t, KindFull)
}

// NameKind monta o nome de um backup do tipo kind (KindFull, KindInc ou KindManual). Com um prefixo antigo (sem "_"), o
// nome sai no formato antigo.
func NameKind(prefix string, t time.Time, kind string) string {
	n := stamp(prefix, t)
	inc, manual := IncSuffix, ManualSuffix
	if !isNew(prefix) {
		inc, manual = legacyInc, legacyManual
	}
	switch kind {
	case KindInc:
		n += inc
	case KindManual:
		n += manual
	}
	return n + ".tar.gz"
}

// Taken lista os nomes que um backup do job no horário t poderia ter (pasta e .tar.gz de cada tipo): se algum já existe,
// o horário está ocupado.
func Taken(prefix string, t time.Time) []string {
	return []string{DirName(prefix, t), NameKind(prefix, t, KindFull), NameKind(prefix, t, KindInc), NameKind(prefix, t, KindManual)}
}

// Pattern é a expressão regular (sem âncoras) dos nomes de backup do job, nos dois formatos: para reconhecer arquivos
// do próprio agente nas pastas que ele salva.
func Pattern(prefix string) string {
	legacy := regexp.QuoteMeta(legacyOf(prefix)) + `-\d{8}-\d{6}(-inc|-manual)?(\.tar\.gz)?`
	if !isNew(prefix) {
		return legacy
	}
	return `(` + regexp.QuoteMeta(prefix) + `_\d{4}-\d{2}-\d{2}_\d{2}h-\d{2}m-\d{2}s(_inc|_manual)?(\.tar\.gz)?|` + legacy + `)`
}

var (
	prefixNew    = regexp.MustCompile(`^([a-z0-9-]+_[a-z0-9-]+)_\d{4}-\d{2}-\d{2}_\d{2}h-\d{2}m-\d{2}s(_inc|_manual)?(\.tar\.gz)?$`)
	prefixLegacy = regexp.MustCompile(`^([a-z0-9-]+)-\d{8}-\d{6}(-inc|-manual)?(\.tar\.gz)?$`)
)

// PrefixOf é o prefixo gravado no próprio nome (ok=false se não for um nome de backup). Para montar a cadeia de um
// backup antigo depois que o agente ou o job mudou de nome: a cadeia dele é a do prefixo com que foi gravado.
func PrefixOf(name string) (string, bool) {
	if m := prefixNew.FindStringSubmatch(name); m != nil {
		return m[1], true
	}
	if m := prefixLegacy.FindStringSubmatch(name); m != nil {
		return m[1], true
	}
	return "", false
}

// Owns diz se name é um backup do job de prefixo prefix (em qualquer dos dois formatos).
func Owns(name, prefix string) bool { _, _, ok := ParseKind(name, prefix); return ok }

// Parse lê um nome do job de prefixo prefix: o carimbo (AAAAMMDD-HHMMSS, no fuso do job, sem fuso no nome) e se é
// incremental.
func Parse(name, prefix string) (stamp string, incremental, ok bool) {
	stamp, kind, ok := ParseKind(name, prefix)
	return stamp, kind == KindInc, ok
}

// ParseKind é Parse devolvendo o tipo (KindFull, KindInc ou KindManual). Aceita o nome novo (se o prefixo for novo) e o
// antigo do mesmo job.
func ParseKind(name, prefix string) (stamp, kind string, ok bool) {
	if isNew(prefix) && strings.HasPrefix(name, prefix) {
		if m := tailNew.FindStringSubmatch(name[len(prefix):]); m != nil {
			t, err := time.Parse(stampLayout, m[1])
			if err != nil {
				return "", "", false
			}
			return t.Format(legacyLayout), kindOf(m[2]), true
		}
	}
	legacy := legacyOf(prefix)
	if !strings.HasPrefix(name, legacy) {
		return "", "", false
	}
	m := tailLegacy.FindStringSubmatch(name[len(legacy):])
	if m == nil {
		return "", "", false
	}
	return m[1], kindOf(m[2]), true
}

func kindOf(suffix string) string {
	switch suffix {
	case IncSuffix, legacyInc:
		return KindInc
	case ManualSuffix, legacyManual:
		return KindManual
	}
	return KindFull
}

// File é um arquivo de backup visto num destino (local, nuvem ou storage).
type File struct {
	Name     string
	Modified time.Time
}

// Chains agrupa os arquivos do job em cadeias de restauração, da mais antiga para a mais nova: cada full (agendado ou
// manual) abre uma cadeia com os incrementais feitos depois dele. Incrementais sem full antes deles (o full foi apagado à
// mão, por exemplo) formam uma cadeia própria.
func Chains(files []File, prefix string) [][]File { return group(files, prefix, false) }

// retentionGroups é Chains para a retenção: um full manual não abre grupo novo, entra no do full agendado anterior (a
// "semana" continua sendo do full agendado até o próximo). Um grupo só sai inteiro, então nenhuma cadeia de restauração
// é cortada no meio.
func retentionGroups(files []File, prefix string) [][]File { return group(files, prefix, true) }

func group(files []File, prefix string, manualJoins bool) [][]File {
	type item struct {
		f     File
		stamp string
		kind  string
	}
	var mine []item
	for _, f := range files {
		if s, k, ok := ParseKind(f.Name, prefix); ok {
			mine = append(mine, item{f, s, k})
		}
	}
	rank := map[string]int{KindFull: 0, KindManual: 1, KindInc: 2} // no mesmo segundo, o full vem antes
	sort.SliceStable(mine, func(i, j int) bool {
		if mine[i].stamp != mine[j].stamp {
			return mine[i].stamp < mine[j].stamp
		}
		return rank[mine[i].kind] < rank[mine[j].kind]
	})
	var out [][]File
	for i, x := range mine {
		opens := x.kind == KindFull || (x.kind == KindManual && !manualJoins)
		if i == 0 || opens {
			out = append(out, []File{x.f})
			continue
		}
		out[len(out)-1] = append(out[len(out)-1], x.f)
	}
	return out
}

// Retention devolve os arquivos a apagar: mantém as keep cadeias mais novas (se keep > 0) e apaga as cadeias cujo
// arquivo MAIS NOVO tem mais de keepDays dias (se keepDays > 0). A cadeia mais nova nunca é apagada. Num job sem
// incrementais cada arquivo é uma cadeia, então "cadeias" e "cópias" são a mesma coisa.
func Retention(files []File, prefix string, keep, keepDays int, now time.Time) []File {
	chains := retentionGroups(files, prefix)
	var del []File
	for i := len(chains) - 1; i >= 0; i-- { // da mais nova para a mais velha (como os logs mostram)
		ch := chains[i]
		age := len(chains) - 1 - i // 0 = a mais nova
		if age == 0 {
			continue
		}
		old := keep > 0 && age >= keep
		if keepDays > 0 {
			if t := stampTime(ch[len(ch)-1], prefix); !t.IsZero() && now.Sub(t) > time.Duration(keepDays)*24*time.Hour {
				old = true
			}
		}
		if old {
			for k := len(ch) - 1; k >= 0; k-- {
				del = append(del, ch[k])
			}
		}
	}
	return del
}

// stampTime é o horário do carimbo no nome (lido como UTC, como sempre foi) ou, sem carimbo legível, a data do arquivo.
func stampTime(f File, prefix string) time.Time {
	if s, _, ok := Parse(f.Name, prefix); ok {
		if t, err := time.Parse("20060102-150405", s); err == nil {
			return t
		}
	}
	return f.Modified
}

// ChainUpTo devolve, em ordem, os arquivos necessários para restaurar name: o full da cadeia e os incrementais até ele.
func ChainUpTo(files []File, prefix, name string) []string {
	for _, ch := range Chains(files, prefix) {
		for i, f := range ch {
			if f.Name == name {
				out := make([]string, 0, i+1)
				for _, x := range ch[:i+1] {
					out = append(out, x.Name)
				}
				return out
			}
		}
	}
	return nil
}
