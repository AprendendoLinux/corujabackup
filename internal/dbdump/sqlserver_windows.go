//go:build windows

package dbdump

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	_ "github.com/microsoft/go-mssqldb/sharedmemory" // conexão local pela memória compartilhada (sem TCP nem SQL Browser)
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type mssqlEngine struct{}

func newSQLServer() engine { return mssqlEngine{} }

func (mssqlEngine) ext() string { return ".bak" }

// master, model e msdb ficam de fora do "todos" (podem ser escolhidos pelo nome); tempdb não tem backup.
func (mssqlEngine) defaultExclude() []string { return []string{"master", "model", "msdb", "tempdb"} }

// qn põe o nome entre colchetes, como o QUOTENAME do SQL Server.
func qn(s string) string { return "[" + strings.ReplaceAll(s, "]", "]]") + "]" }

// mssqlOpen conecta na instância local: pela memória compartilhada (ou pela porta TCP, se o job informar uma), com o
// login SQL do job ou, sem usuário, com a conta do agente (login integrado do Windows).
func mssqlOpen(ctx context.Context, c Config) (*sql.DB, error) {
	inst, ok := SQLServerInstance(c.Host)
	if !ok {
		return nil, fmt.Errorf("instância inválida: %q (informe só o nome da instância desta máquina, como SQLEXPRESS, ou deixe vazio para a padrão)", c.Host)
	}
	u := url.URL{Scheme: "sqlserver", Host: "localhost"}
	q := url.Values{}
	q.Set("database", "master")
	q.Set("app name", "Coruja Backup")
	q.Set("dial timeout", "10")
	if c.Port > 0 {
		u.Host = "127.0.0.1:" + strconv.Itoa(c.Port)
		q.Set("protocol", "tcp")
		q.Set("encrypt", "true")
		q.Set("TrustServerCertificate", "true") // a conexão não sai da máquina
	} else {
		if inst != "" {
			u.Path = inst
		}
		q.Set("protocol", "lpc")
		q.Set("encrypt", "disable")
	}
	if c.User != "" {
		u.User = url.UserPassword(c.User, c.Password)
	}
	u.RawQuery = q.Encode()
	conn, err := mssql.NewConnector(u.String())
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(4)
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(pctx); err != nil {
		db.Close()
		return nil, mssqlConnErr(err, c, inst)
	}
	return db, nil
}

// mssqlConnErr explica a falha de conexão: instância que não existe, serviço parado, login recusado.
func mssqlConnErr(err error, c Config, inst string) error {
	var me mssql.Error
	if errors.As(err, &me) && me.Number == 18456 {
		if c.User == "" {
			return errors.New("o SQL Server recusou a conta do agente (Sistema Local, NT AUTHORITY\\SYSTEM): informe no job um login SQL com permissão de backup, ou dê acesso à conta do agente (no SQL Server, como administrador: CREATE LOGIN [NT AUTHORITY\\SYSTEM] FROM WINDOWS; ALTER SERVER ROLE sysadmin ADD MEMBER [NT AUTHORITY\\SYSTEM])")
		}
		return fmt.Errorf("o SQL Server recusou o login %q: confira o usuário e a senha, e se a instância aceita login SQL (autenticação do SQL Server e do Windows)", c.User)
	}
	name := "MSSQLSERVER"
	if inst != "" {
		name = inst
	}
	installed := SQLServerInstances()
	found := false
	for _, i := range installed {
		if strings.EqualFold(i, name) {
			found = true
		}
	}
	switch {
	case len(installed) == 0:
		return errors.New("não há SQL Server instalado nesta máquina (o agente só faz backup de uma instância instalada na própria máquina)")
	case !found:
		return fmt.Errorf("a instância %s não existe nesta máquina (instâncias instaladas: %s)", name, strings.Join(installed, ", "))
	}
	svcName := "MSSQLSERVER"
	if inst != "" {
		svcName = "MSSQL$" + inst
	}
	if st, serr := serviceState(svcName); serr == nil && st != svc.Running {
		return fmt.Errorf("o serviço do SQL Server (%s) não está rodando: inicie-o em services.msc", svcName)
	}
	if c.Port > 0 {
		return fmt.Errorf("não foi possível conectar no SQL Server pela porta %d (confira se o TCP/IP está ativo no SQL Server Configuration Manager): %v", c.Port, err)
	}
	return fmt.Errorf("não foi possível conectar no SQL Server pela memória compartilhada (confira se o protocolo Memória Compartilhada está ativo no SQL Server Configuration Manager, ou informe a porta TCP da instância): %v", err)
}

// SQLServerInstances lista as instâncias do SQL Server instaladas nesta máquina (MSSQLSERVER é a padrão).
func SQLServerInstances() []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadValueNames(0)
	return names
}

func serviceState(name string) (svc.State, error) {
	m, err := mgr.Connect()
	if err != nil {
		return 0, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	st, err := s.Query()
	return st.State, err
}

func (mssqlEngine) list(ctx context.Context, _ Runner, c Config) ([]string, error) {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT name FROM sys.databases WHERE source_database_id IS NULL AND name <> 'tempdb' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (mssqlEngine) version(ctx context.Context, _ Runner, c Config) string {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return ""
	}
	defer db.Close()
	var ver, ed string
	if db.QueryRowContext(ctx, "SELECT CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(64)), CAST(SERVERPROPERTY('Edition') AS nvarchar(128))").Scan(&ver, &ed) != nil {
		return ""
	}
	major, _, _ := strings.Cut(ver, ".")
	if y := sqlYear(major); y != "" {
		return fmt.Sprintf("%s (%s) %s", y, ver, ed)
	}
	return ver + " " + ed
}

func (mssqlEngine) sizes(ctx context.Context, _ Runner, c Config) (map[string]int64, error) {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT d.name, SUM(CAST(mf.size AS bigint)) * 8192 FROM sys.master_files mf JOIN sys.databases d ON d.database_id = mf.database_id WHERE mf.type = 0 GROUP BY d.name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var n string
		var b int64
		if err := rows.Scan(&n, &b); err != nil {
			return nil, err
		}
		out[n] = b
	}
	return out, rows.Err()
}

// count: tabelas e views do usuário (como no MySQL, para comparar a origem com o que foi restaurado).
func (mssqlEngine) count(ctx context.Context, _ Runner, c Config, dbName string) (int64, error) {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int64
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qn(dbName)+".sys.objects WHERE type IN ('U', 'V') AND is_ms_shipped = 0").Scan(&n)
	return n, err
}

func (mssqlEngine) dump(context.Context, Runner, Config, string, io.Writer) (string, error) {
	return "", errors.New("SQL Server: o backup é gravado direto em arquivo")
}

// check confere a assinatura do formato de backup do SQL Server (Microsoft Tape Format: começa por "TAPE"). A
// conferência completa (RESTORE VERIFYONLY WITH CHECKSUM) já foi feita pelo SQL Server logo depois do backup.
func (mssqlEngine) check(_ context.Context, _ Runner, _ Config, file, _ string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	b := make([]byte, 4)
	if _, err := io.ReadFull(f, b); err != nil || string(b) != "TAPE" {
		return errors.New("o arquivo não é um backup do SQL Server")
	}
	return nil
}

// serviceAccounts: quem grava e lê os arquivos de backup (o SID do serviço da instância, que existe em toda
// instalação, e a conta que roda o serviço, se for outra).
func serviceAccounts(ctx context.Context, db *sql.DB, inst string) []string {
	acc := []string{`NT SERVICE\MSSQLSERVER`}
	if inst != "" {
		acc[0] = `NT SERVICE\MSSQL$` + inst
	}
	var other string
	if db.QueryRowContext(ctx, "SELECT TOP 1 service_account FROM sys.dm_server_services WHERE filename LIKE '%sqlservr.exe%'").Scan(&other) == nil && other != "" &&
		!strings.EqualFold(other, acc[0]) && !strings.EqualFold(other, "LocalSystem") {
		acc = append(acc, other)
	}
	return acc
}

// grantDir dá à conta do serviço do SQL Server acesso à pasta (só às pastas temporárias do agente, apagadas no fim):
// a pasta do agente é fechada para o Sistema e os Administradores, e é o serviço do SQL Server quem grava e lê o .bak.
func grantDir(dir string, accounts []string) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	var ea []windows.EXPLICIT_ACCESS
	for _, a := range accounts {
		sid, _, _, err := windows.LookupSID("", a)
		if err != nil {
			continue
		}
		ea = append(ea, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_READ | windows.GENERIC_WRITE | windows.DELETE,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee:           windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)},
		})
	}
	if len(ea) == 0 {
		return fmt.Errorf("conta do serviço do SQL Server não encontrada (%s)", strings.Join(accounts, ", "))
	}
	acl, err := windows.ACLFromEntries(ea, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// watchPercent acompanha o percent_complete de um BACKUP ou RESTORE da sessão spid até ctx terminar.
func watchPercent(ctx context.Context, db *sql.DB, spid int, report func(pct float64)) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			var p float64
			if db.QueryRowContext(ctx, "SELECT percent_complete FROM sys.dm_exec_requests WHERE session_id = @p1", spid).Scan(&p) == nil && p > 0 {
				report(p)
			}
		}
	}
}

// dumpFile: BACKUP DATABASE com COPY_ONLY (não mexe na sequência de backups diferenciais e de log que o SQL Server já
// tenha) e CHECKSUM, gravado pelo serviço do SQL Server direto em path, e conferido com RESTORE VERIFYONLY.
func (e mssqlEngine) dumpFile(ctx context.Context, c Config, dbName, path string, on func(int64), h Hooks) (string, error) {
	if strings.EqualFold(dbName, "tempdb") {
		return "", errors.New("o tempdb não tem backup (o SQL Server o recria a cada início)")
	}
	inst, _ := SQLServerInstance(c.Host)
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if err := grantDir(filepath.Dir(path), serviceAccounts(ctx, db, inst)); err != nil {
		return "", fmt.Errorf("não foi possível liberar a pasta temporária para o serviço do SQL Server: %w", err)
	}
	var warn string
	var encrypted bool
	if db.QueryRowContext(ctx, "SELECT is_encrypted FROM sys.databases WHERE name = @p1", dbName).Scan(&encrypted) == nil && encrypted {
		warn = "o banco usa criptografia transparente (TDE): para restaurar em outro SQL Server, é preciso também o certificado da criptografia (faça backup dele à parte)"
	}
	var size int64
	_ = db.QueryRowContext(ctx, "SELECT SUM(CAST(size AS bigint)) * 8192 FROM sys.master_files WHERE database_id = DB_ID(@p1) AND type = 0", dbName).Scan(&size)
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var spid int
	if err := conn.QueryRowContext(ctx, "SELECT @@SPID").Scan(&spid); err != nil {
		return "", err
	}
	wctx, stop := context.WithCancel(ctx)
	go watchPercent(wctx, db, spid, func(p float64) { on(int64(p / 100 * float64(size))) })
	_, err = conn.ExecContext(ctx, "BACKUP DATABASE @p1 TO DISK = @p2 WITH COPY_ONLY, CHECKSUM, INIT, FORMAT, NAME = N'Coruja Backup', DESCRIPTION = N'Cópia avulsa (COPY_ONLY) do Coruja Backup'", dbName, path)
	stop()
	if err != nil {
		os.Remove(path)
		return "", mssqlOpErr(c, "o backup", err)
	}
	if _, err := conn.ExecContext(ctx, "RESTORE VERIFYONLY FROM DISK = @p1 WITH CHECKSUM", path); err != nil {
		os.Remove(path)
		return "", mssqlOpErr(c, "a conferência do backup (RESTORE VERIFYONLY)", err)
	}
	h.log("info", "banco %s: backup nativo do SQL Server (cópia avulsa, COPY_ONLY) conferido pelo próprio SQL Server (RESTORE VERIFYONLY com CHECKSUM)", dbName)
	return warn, nil
}

// mssqlOpErr deixa só a mensagem do SQL Server (sem o prefixo do driver) e, se faltar permissão, diz o que fazer.
func mssqlOpErr(c Config, what string, err error) error {
	var me mssql.Error
	if errors.As(err, &me) {
		var msgs []string
		denied := false
		for _, m := range me.All {
			if m.Class > 10 {
				msgs = append(msgs, m.Message)
			}
			switch m.Number {
			case 262, 916, 229, 3110, 15247, 1801:
				denied = denied || m.Number != 1801
			}
		}
		if len(msgs) == 0 {
			msgs = []string{me.Message}
		}
		if denied {
			return fmt.Errorf("%s: sem permissão no SQL Server. %s (o SQL Server disse: %s)", what, permHint(c), strings.Join(msgs, " "))
		}
		return fmt.Errorf("%s falhou: %s", what, strings.Join(msgs, " "))
	}
	return fmt.Errorf("%s falhou: %w", what, err)
}

// agentAccount é o nome da conta do agente nesta máquina, como o SQL Server a conhece (no Windows em português, o
// Sistema Local é AUTORIDADE NT\SISTEMA; em inglês, NT AUTHORITY\SYSTEM).
func agentAccount() string {
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		if acc, dom, _, err := u.User.Sid.LookupAccount(""); err == nil {
			return dom + `\` + acc
		}
	}
	return `NT AUTHORITY\SYSTEM`
}

// permHint explica como dar ao login do job a permissão de backup (e de restauração).
func permHint(c Config) string {
	if c.User == "" {
		a := agentAccount()
		// o comando vale com ou sem o login criado (o SQL Server Express já cria o do Sistema Local, sem permissões)
		return fmt.Sprintf("O agente entra com a conta %s (login do Windows). Dê a ela permissão, no SQL Server Management Studio ou no sqlcmd, como administrador: "+
			"IF SUSER_ID(N'%s') IS NULL CREATE LOGIN [%s] FROM WINDOWS; ALTER SERVER ROLE sysadmin ADD MEMBER [%s]. "+
			"Ou informe no job um login SQL que já tenha essa permissão", a, a, a, a)
	}
	return fmt.Sprintf("O login %s precisa ser sysadmin, ou ter db_backupoperator em cada banco salvo (e dbcreator para o teste de restauração e as restaurações)", c.User)
}

// checkPerms confere, no Testar conexão, se o login consegue fazer o backup de cada banco (e criar bancos, para o
// teste de restauração): listar os bancos todo login consegue, o backup não.
func (mssqlEngine) checkPerms(ctx context.Context, c Config, dbs []string, restore bool) error {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	var missing []string
	for _, d := range dbs {
		var ok sql.NullInt64
		if err := db.QueryRowContext(ctx, "SELECT HAS_PERMS_BY_NAME(@p1, 'DATABASE', 'BACKUP DATABASE')", d).Scan(&ok); err != nil || !ok.Valid || ok.Int64 == 0 {
			missing = append(missing, d)
		}
	}
	var create sql.NullInt64
	noCreate := restore && (db.QueryRowContext(ctx, "SELECT HAS_PERMS_BY_NAME(NULL, NULL, 'CREATE ANY DATABASE')").Scan(&create) != nil || !create.Valid || create.Int64 == 0)
	switch {
	case len(missing) > 0:
		return fmt.Errorf("a conexão funciona, mas sem permissão de backup em: %s. %s", strings.Join(missing, ", "), permHint(c))
	case noCreate:
		return fmt.Errorf("a conexão e o backup funcionam, mas o teste de restauração real precisa criar um banco temporário, e o login não pode criar bancos. %s (ou escolha \"Só estrutura\" no teste de restauração)", permHint(c))
	}
	return nil
}

type bakFile struct {
	logical, physical, kind string
}

// restoreInto: RESTORE DATABASE com MOVE para arquivos novos (num banco com outro nome, os arquivos do original nunca
// são tocados); sobrescrevendo, os arquivos do banco existente são reaproveitados.
func (e mssqlEngine) restoreInto(ctx context.Context, c Config, f DumpFile, target string, exists, overwrite bool, h Hooks) (int64, error) {
	switch strings.ToLower(target) {
	case "master", "model", "msdb", "tempdb":
		return 0, fmt.Errorf("o banco de sistema %s não é restaurado pelo Coruja (exige o SQL Server em modo de usuário único): restaure-o com outro nome para consultar", target)
	}
	inst, _ := SQLServerInstance(c.Host)
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	if err := grantDir(filepath.Dir(f.Path), serviceAccounts(ctx, db, inst)); err != nil {
		return 0, fmt.Errorf("não foi possível liberar o arquivo para o serviço do SQL Server: %w", err)
	}
	files, err := bakFiles(ctx, c, db, f.Path)
	if err != nil {
		return 0, err
	}
	var dataDir, logDir string
	var dd, ld sql.NullString
	_ = db.QueryRowContext(ctx, "SELECT CAST(SERVERPROPERTY('InstanceDefaultDataPath') AS nvarchar(4000)), CAST(SERVERPROPERTY('InstanceDefaultLogPath') AS nvarchar(4000))").Scan(&dd, &ld)
	dataDir, logDir = dd.String, ld.String
	if dataDir == "" { // antes do SQL Server 2012 essas propriedades não existem: a pasta do master serve
		var mp string
		if db.QueryRowContext(ctx, "SELECT physical_name FROM sys.master_files WHERE database_id = 1 AND file_id = 1").Scan(&mp) == nil {
			dataDir = filepath.Dir(mp)
		}
	}
	if dataDir == "" {
		return 0, errors.New("não foi possível descobrir a pasta de dados da instância")
	}
	if logDir == "" {
		logDir = dataDir
	}
	current := map[string]string{} // sobrescrevendo: nome lógico → arquivo atual do banco existente
	if exists && overwrite {
		rows, err := db.QueryContext(ctx, "SELECT name, physical_name FROM sys.master_files WHERE database_id = DB_ID(@p1)", target)
		if err == nil {
			for rows.Next() {
				var n, p string
				if rows.Scan(&n, &p) == nil {
					current[strings.ToLower(n)] = p
				}
			}
			rows.Close()
		}
	}
	args := []any{target, f.Path}
	var moves []string
	firstData, logs := true, 0
	for _, bf := range files {
		dst := current[strings.ToLower(bf.logical)]
		if dst == "" {
			dir, name := dataDir, ""
			switch {
			case bf.kind == "L":
				dir = logDir
				logs++
				name = target + "_log.ldf"
				if logs > 1 {
					name = fmt.Sprintf("%s_log%d.ldf", target, logs)
				}
			case bf.kind == "D" && firstData:
				name = target + ".mdf"
				firstData = false
			case bf.kind == "D":
				name = target + "_" + safeFile(bf.logical) + ".ndf"
			default: // FILESTREAM e afins: uma pasta
				name = target + "_" + safeFile(bf.logical)
			}
			dst = freePath(filepath.Join(dir, name))
		}
		args = append(args, bf.logical, dst)
		moves = append(moves, fmt.Sprintf("MOVE @p%d TO @p%d", len(args)-1, len(args)))
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if exists && overwrite {
		h.log("warn", "desconectando quem estiver usando o banco %s para substituí-lo pelo backup", target)
		if _, err := conn.ExecContext(ctx, "ALTER DATABASE "+qn(target)+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE"); err != nil {
			return 0, mssqlOpErr(c, "a preparação do banco "+target, err)
		}
	}
	stmt := "RESTORE DATABASE @p1 FROM DISK = @p2 WITH " + strings.Join(moves, ", ") + ", RECOVERY, CHECKSUM"
	if exists && overwrite {
		stmt += ", REPLACE"
	}
	var spid int
	_ = conn.QueryRowContext(ctx, "SELECT @@SPID").Scan(&spid)
	wctx, stop := context.WithCancel(ctx)
	go watchPercent(wctx, db, spid, func(p float64) { h.progress(PhaseRestore, target, "bytes", int64(p/100*float64(f.Bytes)), f.Bytes) })
	h.log("info", "restaurando %s em %s (%s)", f.DB, target, sqlRunner{inst}.Where())
	_, err = conn.ExecContext(ctx, stmt, args...)
	stop()
	if exists && overwrite {
		_, _ = conn.ExecContext(context.Background(), "IF DB_ID(@p1) IS NOT NULL ALTER DATABASE "+qn(target)+" SET MULTI_USER", target)
	}
	if err != nil {
		return 0, mssqlOpErr(c, "a restauração", err)
	}
	h.progress(PhaseRestore, target, "bytes", f.Bytes, f.Bytes)
	if orphans := orphanUsers(ctx, db, target); len(orphans) > 0 {
		h.log("warn", "banco %s: usuário(s) sem login correspondente nesta instância (órfãos): %s. Crie os logins e associe-os (ALTER USER ... WITH LOGIN = ...)", target, strings.Join(orphans, ", "))
	}
	n, err := e.count(ctx, nil, c, target)
	if err != nil {
		h.log("warn", "restaurado, mas não foi possível contar as tabelas de %s: %v", target, err)
		return -1, nil
	}
	return n, nil
}

// bakFiles lê os arquivos (dados, log, FILESTREAM) que estão dentro do backup.
func bakFiles(ctx context.Context, c Config, db *sql.DB, path string) ([]bakFile, error) {
	rows, err := db.QueryContext(ctx, "RESTORE FILELISTONLY FROM DISK = @p1", path)
	if err != nil {
		return nil, mssqlOpErr(c, "a leitura do backup", err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []bakFile
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		var bf bakFile
		for i, col := range cols {
			s := fmt.Sprint(vals[i])
			switch strings.ToLower(col) {
			case "logicalname":
				bf.logical = s
			case "physicalname":
				bf.physical = s
			case "type":
				bf.kind = strings.ToUpper(s)
			}
		}
		out = append(out, bf)
	}
	if len(out) == 0 {
		return nil, errors.New("o backup não traz nenhum arquivo de dados")
	}
	return out, rows.Err()
}

// orphanUsers: usuários do banco restaurado sem login correspondente na instância.
func orphanUsers(ctx context.Context, db *sql.DB, target string) []string {
	rows, err := db.QueryContext(ctx, "SELECT dp.name FROM "+qn(target)+".sys.database_principals dp LEFT JOIN sys.server_principals sp ON dp.sid = sp.sid "+
		"WHERE dp.type IN ('S', 'U', 'G') AND dp.principal_id > 4 AND dp.authentication_type <> 0 AND sp.sid IS NULL")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

func safeFile(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
}

// freePath devolve p, ou p com um sufixo se já houver um arquivo com esse nome (nunca sobrescreve o que não é do banco).
func freePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	return strings.TrimSuffix(p, ext) + "_" + randHex(3) + ext
}

func (mssqlEngine) drop(ctx context.Context, _ Runner, c Config, name string) error {
	db, err := mssqlOpen(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "IF DB_ID(@p1) IS NOT NULL BEGIN ALTER DATABASE "+qn(name)+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+qn(name)+"; END", name)
	return err
}
