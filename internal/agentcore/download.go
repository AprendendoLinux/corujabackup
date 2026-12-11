package agentcore

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/klauspost/compress/gzip"
	"google.golang.org/grpc"
)

// DownloadStream abre o fluxo de download com o Server (nil = sem conexão).
type DownloadStream func(ctx context.Context) (grpc.ClientStreamingClient[pb.DownloadChunk, pb.DownloadDone], error)

type downloader struct {
	mu sync.Mutex
	fn DownloadStream
}

func (d *downloader) get() DownloadStream {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fn
}

// SetDownloader liga/desliga a abertura de downloads (enquanto houver conexão com o Server).
func (c *Core) SetDownloader(f DownloadStream) {
	c.dl.mu.Lock()
	c.dl.fn = f
	c.dl.mu.Unlock()
}

const chunkSize = 256 << 10

// chunkWriter junta o que for escrito em pedaços e os envia pelo fluxo.
type chunkWriter struct {
	s     grpc.ClientStreamingClient[pb.DownloadChunk, pb.DownloadDone]
	id    string
	name  string
	buf   []byte
	first bool
	n     int64
	m     *Meter // andamento (0.0.65): o que já foi enviado
	al    *actionLog
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		room := chunkSize - len(w.buf)
		if room > len(p) {
			room = len(p)
		}
		w.buf = append(w.buf, p[:room]...)
		p = p[room:]
		if len(w.buf) == chunkSize {
			if err := w.flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (w *chunkWriter) flush() error {
	m := &pb.DownloadChunk{Data: w.buf}
	if !w.first {
		m.Id, m.FileName, w.first = w.id, w.name, true
	}
	w.n += int64(len(w.buf))
	w.m.Add(int64(len(w.buf)))
	if w.al != nil {
		w.al.bytes.Store(w.n)
	}
	pb.FixUTF8(m)
	err := w.s.Send(m)
	w.buf = make([]byte, 0, chunkSize)
	return err
}

// download entrega ao Server (e daí ao navegador) o que foi escolhido de um backup: um arquivo como está ou um .zip
// com arquivos e pastas, cada item tirado do pacote da cadeia que guarda aquela versão.
func (c *Core) download(ctx context.Context, act *pb.AgentAction, al *actionLog) error {
	open := c.dl.get()
	if open == nil {
		return errors.New("sem conexão com o Server")
	}
	s, err := open(ctx)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		_ = s.Send(&pb.DownloadChunk{Id: act.DownloadId, Error: err.Error()})
		_, _ = s.CloseAndRecv()
		return err
	}
	if len(act.Paths) == 0 || len(act.Paths) > 5000 {
		return fail(errors.New("escolha o que baixar"))
	}
	if act.Members { // arquivos de dentro do backup, pelo nome (0.0.65; ex.: os do MikroTik)
		w := &chunkWriter{s: s, id: act.DownloadId, buf: make([]byte, 0, chunkSize), m: MeterFrom(ctx), al: al}
		fname, err := c.membersDownload(ctx, act, al, w)
		return c.endDownload(ctx, s, w, fname, err, al, fail)
	}
	if act.DbDumps { // dumps de bancos (0.0.65)
		w := &chunkWriter{s: s, id: act.DownloadId, buf: make([]byte, 0, chunkSize), m: MeterFrom(ctx), al: al}
		fname, err := c.dumpDownload(ctx, act, al, w)
		return c.endDownload(ctx, s, w, fname, err, al, fail)
	}
	cat, err := c.catalogFor(ctx, act, al)
	if err != nil {
		return fail(err)
	}
	groups, n := selectFiles(cat, act.Paths)
	if n == 0 {
		return fail(errors.New("nenhum dos itens escolhidos está neste backup"))
	}
	single := ""
	if !act.Zip {
		p := path.Clean("/" + act.Paths[0])
		if m, ok := cat.Files.Get(p); !ok || len(act.Paths) != 1 || !os.FileMode(m.Mode).IsRegular() {
			return fail(errors.New("para baixar sem compactar, escolha um único arquivo"))
		}
		single = strings.TrimPrefix(p, "/")
	}
	fname := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(act.FileName, ".tar.gz"), "-inc"), "_inc") + ".zip"
	if single != "" {
		fname = path.Base(single)
	}
	// a barra acompanha a leitura do backup, que é o que leva tempo (0.0.69): contando só o que já tinha sido enviado,
	// ela ficava parada enquanto o agente atravessava o backup até o primeiro item pedido
	MeterFrom(ctx).Phase(PhaseSending, fname, UnitBytes, readPlan(act, cat, groups))
	ctx = countReading(ctx)
	w := &chunkWriter{s: s, id: act.DownloadId, name: fname, buf: make([]byte, 0, chunkSize), al: al}
	if single != "" {
		found := false
		err = c.eachSelected(ctx, act, al, cat, groups, chainShas(act), func(h *tar.Header, r io.Reader, _ string) error {
			if h.Typeflag != tar.TypeReg {
				return nil
			}
			found = true
			_, err := io.Copy(w, ctxRd(ctx, r))
			return err
		})
		if err == nil && !found {
			err = fmt.Errorf("%s não está no arquivo de backup", single)
		}
	} else {
		zw := zip.NewWriter(w)
		err = c.eachSelected(ctx, act, al, cat, groups, chainShas(act), func(h *tar.Header, r io.Reader, rel string) error {
			return zipEntry(ctx, zw, h, r, rel)
		})
		if cerr := zw.Close(); err == nil {
			err = cerr
		}
	}
	return c.endDownload(ctx, s, w, fname, err, al, fail)
}

// eachMember percorre o .tar.gz chamando fn para os itens aceitos por keep.
// errEnough, devolvido por fn, encerra a leitura sem erro: o que se queria já foi lido. Sem ele, um arquivo de vários GiB
// era descompactado até o fim mesmo quando o item pedido (ex.: o dump de um banco pequeno) estava no começo.
var errEnough = errors.New("já foi lido o que se queria")

func eachMember(ctx context.Context, archive string, keep func(rel string) bool, fn func(h *tar.Header, r io.Reader, rel string) error) error {
	return eachMemberVia(ctx, archive, nil, keep, fn)
}

// eachMemberVia é eachMember lendo o arquivo por wrap (ex.: o medidor de andamento, sobre os bytes do .tar.gz).
func eachMemberVia(ctx context.Context, archive string, wrap func(io.Reader) io.Reader, keep func(rel string) bool, fn func(h *tar.Header, r io.Reader, rel string) error) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	var src io.Reader = f
	if wrap != nil {
		src = wrap(f)
	}
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		if rel == "" || rel == manifestName || !keep(rel) {
			continue
		}
		if err := fn(h, tr, rel); err != nil {
			if errors.Is(err, errEnough) {
				return nil
			}
			return err
		}
	}
}

func copyMember(ctx context.Context, archive, rel string, w io.Writer) error {
	found := false
	err := eachMember(ctx, archive, func(r string) bool { return r == rel }, func(h *tar.Header, r io.Reader, _ string) error {
		if h.Typeflag != tar.TypeReg {
			return nil
		}
		found = true
		if _, err := io.Copy(w, ctxRd(ctx, r)); err != nil {
			return err
		}
		return errEnough
	})
	if err == nil && !found {
		err = fmt.Errorf("%s não está no arquivo de backup", rel)
	}
	return err
}

// zipMembers acrescenta ao .zip os itens escolhidos (arquivos, pastas e atalhos) de um pacote.
func zipMembers(ctx context.Context, archive string, want map[string]bool, zw *zip.Writer) error {
	return eachMember(ctx, archive, func(r string) bool { return want[r] }, func(h *tar.Header, r io.Reader, rel string) error {
		return zipEntry(ctx, zw, h, r, rel)
	})
}

// zipEntry acrescenta um item do tar ao .zip.
func zipEntry(ctx context.Context, zw *zip.Writer, h *tar.Header, r io.Reader, rel string) error {
	fh := &zip.FileHeader{Name: rel, Modified: h.ModTime, Method: zip.Deflate}
	switch h.Typeflag {
	case tar.TypeDir:
		fh.Name, fh.Method = rel+"/", zip.Store
		fh.SetMode(os.ModeDir | os.FileMode(h.Mode)&0o777)
		_, err := zw.CreateHeader(fh)
		return err
	case tar.TypeSymlink:
		fh.Method = zip.Store
		fh.SetMode(os.ModeSymlink | 0o777)
		out, err := zw.CreateHeader(fh)
		if err == nil {
			_, err = io.WriteString(out, h.Linkname)
		}
		return err
	case tar.TypeReg:
		fh.SetMode(os.FileMode(h.Mode) & 0o777)
		out, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, ctxRd(ctx, r))
		return err
	}
	return nil
}

// endDownload termina o envio ao Server (o último pedaço e a confirmação) e registra o resultado.
func (c *Core) endDownload(ctx context.Context, s grpc.ClientStreamingClient[pb.DownloadChunk, pb.DownloadDone], w *chunkWriter, fname string, err error, al *actionLog, fail func(error) error) error {
	if err == nil && (len(w.buf) > 0 || !w.first) {
		err = w.flush()
	}
	if errors.Is(err, io.EOF) || (err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "transport")) {
		return errors.New("o download foi interrompido (o navegador cancelou ou a conexão caiu)")
	}
	if err != nil {
		return fail(err)
	}
	if _, err := s.CloseAndRecv(); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("o download foi interrompido (o navegador cancelou ou a conexão caiu)")
		}
		return err
	}
	al.logf("info", "download entregue: %s (%s)", fname, HumanBytes(w.n))
	al.flush("ok", "download entregue", nil)
	return nil
}
