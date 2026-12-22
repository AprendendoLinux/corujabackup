package dbdump

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// RestoreInto restaura o dump f de um banco no servidor de cfg, com o nome target. Por padrão o banco não pode existir
// (restaurar num banco novo, ao lado do original). Com overwrite, um banco existente com esse nome é APAGADO e recriado,
// para ficar exatamente como no backup. Devolve a quantidade de tabelas/coleções do banco restaurado.
func RestoreInto(ctx context.Context, r Runner, cfg Config, f DumpFile, target string, overwrite bool, h Hooks) (int64, error) {
	if f.DB == "" || f.Path == "" {
		return 0, errors.New("arquivo de dump sem banco")
	}
	if !ValidName(target) {
		return 0, fmt.Errorf("nome de banco inválido: %q", target)
	}
	e := newEngine(cfg.Engine)
	all, err := e.list(ctx, r, cfg)
	if err != nil {
		return 0, fmt.Errorf("não foi possível listar os bancos do servidor: %w", err)
	}
	exists := false
	for _, d := range all {
		if d == target {
			exists = true
		}
	}
	if exists && !overwrite {
		return 0, fmt.Errorf("o banco %q já existe no servidor: escolha outro nome (ou, como administrador, sobrescreva)", target)
	}
	if ri, ok := e.(intoRestorer); ok {
		return ri.restoreInto(ctx, cfg, f, target, exists, overwrite, h)
	}
	file, err := os.Open(f.Path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var in io.Reader = file
	if h.Progress != nil { // andamento (0.0.65): quanto do dump já foi entregue ao servidor de banco
		in = &progressReader{r: file, total: f.Bytes, report: func(n, t int64) { h.progress(PhaseRestore, target, "bytes", n, t) }}
	}
	var cmd Cmd
	owned := 0 // MySQL/MariaDB: objetos que passaram a ser de quem restaura
	switch cfg.Engine {
	case EngineMySQL, EngineMariaDB:
		me := mysqlEngine{}
		if exists {
			h.log("warn", "apagando o banco %s para recriá-lo a partir do backup", target)
			if _, err := me.query(ctx, r, cfg, "DROP DATABASE `"+target+"`"); err != nil {
				return 0, fmt.Errorf("não foi possível apagar o banco %s: %w", target, err)
			}
		}
		// o dump cria o banco e entra nele (CREATE DATABASE / USE): só essas linhas trocam o nome, mantendo o charset. Numa
		// cópia com outro nome, os objetos com dono (views, triggers, rotinas, eventos) passam a ser de quem restaura
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(renameMySQLDump(in, pw, f.DB, target, &owned)) }()
		cmd = Cmd{Args: wrap("mariadb|mysql", append(me.conn(cfg), "--default-character-set=utf8mb4")...), Env: me.env(cfg), Stdin: pr}
	case EnginePostgres:
		pe := pgEngine{}
		if exists {
			h.log("warn", "apagando o banco %s para recriá-lo a partir do backup", target)
			if _, err := pe.query(ctx, r, cfg, "postgres", `DROP DATABASE "`+target+`" WITH (FORCE)`); err != nil {
				if _, err2 := pe.query(ctx, r, cfg, "postgres", `DROP DATABASE "`+target+`"`); err2 != nil {
					return 0, fmt.Errorf("não foi possível apagar o banco %s (há conexões abertas?): %w", target, err)
				}
			}
		}
		if _, err := pe.query(ctx, r, cfg, "postgres", `CREATE DATABASE "`+target+`"`); err != nil {
			return 0, fmt.Errorf("não foi possível criar o banco %s: %w", target, err)
		}
		cmd = Cmd{Args: wrap("pg_restore", append(pe.conn(cfg), "-d", target, "--no-owner", "--no-privileges", "--exit-on-error")...), Env: pe.env(cfg), Stdin: in}
	case EngineMongo:
		if exists {
			h.log("warn", "apagando o banco %s para recriá-lo a partir do backup", target)
			if _, err := (mongoEngine{}).eval(ctx, r, cfg, `db.getSiblingDB("`+target+`").dropDatabase()`); err != nil {
				return 0, fmt.Errorf("não foi possível apagar o banco %s: %w", target, err)
			}
		}
		args := append(mongoEngine{}.conn(cfg), "--archive", "--gzip", "--nsFrom", f.DB+".*", "--nsTo", target+".*", "--nsInclude", f.DB+".*")
		if overwrite {
			args = append(args, "--drop")
		}
		cmd = Cmd{Args: wrap("mongorestore", args...), Env: envFor(cfg), Stdin: in}
	default:
		return 0, fmt.Errorf("motor desconhecido: %q", cfg.Engine)
	}
	cmd.Stdout = io.Discard
	h.log("info", "restaurando %s em %s (%s)", f.DB, target, r.Where())
	code, se, err := r.Run(ctx, cmd)
	if err != nil {
		return 0, err
	}
	if code != 0 {
		return 0, fmt.Errorf("a restauração falhou (código %d): %s", code, clip(se))
	}
	if owned > 0 {
		h.log("info", "%d view(s), trigger(s), rotina(s) ou evento(s) passaram a pertencer ao usuário da restauração (DEFINER): numa cópia com outro nome, o dono original pode não ter permissão no banco novo", owned)
	}
	n, err := e.count(ctx, r, cfg, target)
	if err != nil {
		h.log("warn", "restaurado, mas não foi possível contar as tabelas de %s: %v", target, err)
		return -1, nil
	}
	return n, nil
}

// renameMySQLDump copia o dump trocando o nome do banco só nas linhas CREATE DATABASE e USE (as do --databases), e
// sempre sem a linha SET @@GLOBAL.GTID_PURGED (veja abaixo). As
// linhas de dados podem ser enormes: a leitura não tem limite de tamanho de linha.
//
// Com outro nome (cópia ao lado do original), o DEFINER das views, triggers, rotinas e eventos vira CURRENT_USER (quem
// restaura): o dono original costuma ter permissão só no banco original, e o MySQL recusaria as views no banco novo
// (erro 1356). Só as linhas de definição (começando por "/*!" ou "CREATE ") são tocadas, nunca as de dados; owned conta
// as trocas. Com o mesmo nome, o dump é restaurado como está.
//
// Trigger, rotina ou evento com ";" no fim do corpo (0.0.92): criados por um conector ou por um arquivo de migração
// ("... SET MESSAGE_TEXT='x'; -- comentário"), o MySQL guarda o ";" no corpo, e o mysqldump o escreve antes do fim do
// bloco versionado ("...='x'; */;;"); restaurar esse dump falha com o erro 1064 "near ' */'". Dentro dos blocos
// DELIMITER ;; (só definições, nunca dados), esse ";" sai: o corpo continua o mesmo.
func renameMySQLDump(in io.Reader, out io.Writer, from, to string, owned *int) error {
	br := bufio.NewReaderSize(in, 1<<20)
	bw := bufio.NewWriterSize(out, 1<<20)
	oldQ, newQ := "`"+from+"`", "`"+to+"`"
	skipGTID, routines := false, false
	for {
		line, err := br.ReadString('\n')
		switch {
		case strings.HasPrefix(line, "DELIMITER ;;"):
			routines = true
		case strings.HasPrefix(line, "DELIMITER ;"):
			routines = false
		case routines:
			line = fixBodySemicolon(line)
		}
		// GTID (0.0.60): o dump de um servidor com GTID traz SET @@GLOBAL.GTID_PURGED, que só pode ser aplicado num servidor
		// sem GTIDs executados: o segundo banco restaurado no mesmo servidor falharia (erro 3546). A linha não tem dados
		// do banco: fica de fora (ela pode continuar nas linhas seguintes, até o ";").
		if skipGTID || strings.HasPrefix(line, "SET @@GLOBAL.GTID_PURGED") {
			skipGTID = !strings.HasSuffix(strings.TrimSpace(line), ";")
			if errors.Is(err, io.EOF) {
				return bw.Flush()
			}
			if err != nil {
				return err
			}
			continue
		}
		if from != to && (strings.HasPrefix(line, "CREATE DATABASE ") || strings.HasPrefix(line, "USE `")) {
			line = strings.Replace(line, oldQ, newQ, 1)
		} else if from != to && (strings.HasPrefix(line, "/*!") || strings.HasPrefix(line, "CREATE ")) {
			if loc := definerRE.FindStringIndex(line); loc != nil {
				line = line[:loc[0]] + "DEFINER=CURRENT_USER" + line[loc[1]:]
				if owned != nil {
					*owned++
				}
			}
		}
		if _, werr := bw.WriteString(line); werr != nil {
			return werr
		}
		if errors.Is(err, io.EOF) {
			return bw.Flush()
		}
		if err != nil {
			return err
		}
	}
}

// bodyEndRE acha o fim de uma definição com ";" sobrando no corpo: "...; */;;" (ou "...; */ ;;", nos eventos).
var bodyEndRE = regexp.MustCompile(`;\s*\*/(\s*;;\s*)$`)

// fixBodySemicolon tira o ";" sobrando no fim do corpo de uma definição (veja renameMySQLDump).
func fixBodySemicolon(line string) string {
	if !strings.Contains(line, "*/") {
		return line
	}
	return bodyEndRE.ReplaceAllString(line, " */$1")
}

// progressReader conta o que foi lido e informa a cada 1 MiB.
type progressReader struct {
	r        io.Reader
	n, total int64
	last     int64
	report   func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	if p.n-p.last >= 1<<20 || err != nil {
		p.last = p.n
		p.report(p.n, p.total)
	}
	return n, err
}

// DropDatabase apaga um banco (o temporário do teste de restauração na própria instância).
func DropDatabase(ctx context.Context, r Runner, cfg Config, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("nome de banco inválido: %q", name)
	}
	switch e := newEngine(cfg.Engine).(type) {
	case dropper:
		return e.drop(ctx, r, cfg, name)
	case mysqlEngine:
		_, err := e.query(ctx, r, cfg, "DROP DATABASE IF EXISTS `"+name+"`")
		return err
	case pgEngine:
		if _, err := e.query(ctx, r, cfg, "postgres", `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`); err != nil {
			_, err2 := e.query(ctx, r, cfg, "postgres", `DROP DATABASE IF EXISTS "`+name+`"`)
			return err2
		}
		return nil
	case mongoEngine:
		_, err := e.eval(ctx, r, cfg, `db.getSiblingDB("`+name+`").dropDatabase()`)
		return err
	}
	return fmt.Errorf("motor desconhecido: %q", cfg.Engine)
}

// RestoreTestSameServer é o teste de restauração real sem Docker (agente Windows, 0.0.92): cada banco é restaurado
// num banco temporário da própria instância (coruja_teste_xxxx), conferido com a origem e apagado em seguida.
func RestoreTestSameServer(ctx context.Context, r Runner, cfg Config, out *Output, h Hooks) error {
	total := int64(countDumps(out))
	var done int64
	for _, f := range out.Files {
		if f.DB == "" {
			continue
		}
		tmp := "coruja_teste_" + randHex(4)
		th := Hooks{Logf: func(string, string, ...any) {}} // o log do teste é este aqui; o da restauração ficaria repetido
		h.progress(PhaseRestoreTest, "banco "+f.DB, "items", done, total)
		n, err := RestoreInto(ctx, r, cfg, f, tmp, false, th)
		if derr := DropDatabase(context.WithoutCancel(ctx), r, cfg, tmp); derr != nil {
			h.log("warn", "não foi possível apagar o banco temporário %s do teste: %v (apague-o à mão)", tmp, derr)
		}
		if err != nil {
			return fmt.Errorf("banco %s: %w", f.DB, err)
		}
		if n >= 0 && f.Tables > 0 && n != f.Tables {
			return fmt.Errorf("banco %s: restaurado com %d tabela(s)/view(s), a origem tem %d", f.DB, n, f.Tables)
		}
		h.log("info", "teste de restauração: %s restaurado num banco temporário da própria instância (%d tabela(s)/coleção(ões), igual à origem) e apagado", f.DB, n)
		done++
	}
	h.progress(PhaseRestoreTest, "", "items", total, total)
	return nil
}
