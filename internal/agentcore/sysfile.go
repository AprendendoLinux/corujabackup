package agentcore

// O que cada sistema conta de um arquivo além de fs.FileInfo: no Linux, dono, inode, dispositivo, ctime e links físicos
// (syscall.Stat_t); no Windows, só a data de criação (que muda numa cópia, mesmo com a data de modificação preservada).

// sysInfo são esses dados; Have diz se o sistema os deu.
type sysInfo struct {
	Uid, Gid int
	Ino, Dev uint64
	CTime    int64 // ns; no Windows, a data de criação
	Nlink    uint64
	Owner    bool // Uid e Gid valem
	Have     bool
}
