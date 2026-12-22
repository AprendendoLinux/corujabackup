// Package diskspace mede o espaço de um sistema de arquivos, no Linux (statfs) e no Windows (GetDiskFreeSpaceEx).
package diskspace

// Usage é o espaço do sistema de arquivos onde fica uma pasta.
type Usage struct {
	Total    int64 // tamanho total
	Free     int64 // livre para usuários comuns (no Linux, sem o espaço reservado ao root)
	Used     int64 // ocupado de fato, como o df (o percentual em uso é Used/(Used+Free))
	ReadOnly bool
}

// Of mede o sistema de arquivos onde fica p.
func Of(p string) (Usage, error) { return of(p) }
