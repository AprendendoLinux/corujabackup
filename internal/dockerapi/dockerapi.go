// Package dockerapi é um cliente mínimo da Docker Engine API pelo socket Unix (sem depender do binário "docker").
// Cobre só o que o Coruja Backup precisa: listar/inspecionar contêineres, executar comandos dentro deles (com
// entrada/saída por streaming) e criar/remover contêineres descartáveis para o teste de restauração.
package dockerapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultSocket = "/var/run/docker.sock"

type Client struct {
	Socket string
	HTTP   *http.Client
}

func New(socket string) *Client {
	if socket == "" {
		socket = DefaultSocket
	}
	c := &Client{Socket: socket}
	c.HTTP = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		},
	}}
	return c
}

// Available diz se o daemon responde no socket.
func (c *Client) Available(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://docker/_ping", nil)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker: HTTP %d: %s", e.Status, e.Message) }

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("não foi possível falar com o Docker (%s): %w", c.Socket, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		var m struct{ Message string }
		_ = json.Unmarshal(b, &m)
		if m.Message == "" {
			m.Message = strings.TrimSpace(string(b))
		}
		return &APIError{Status: resp.StatusCode, Message: m.Message}
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

type Container struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

func (c Container) Name() string {
	if len(c.Names) == 0 {
		return c.ID[:12]
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func (c *Client) List(ctx context.Context) ([]Container, error) {
	var out []Container
	return out, c.do(ctx, "GET", "/containers/json", nil, &out)
}

type Inspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	State  struct{ Running bool }
	Config struct {
		Image  string
		Env    []string
		Labels map[string]string
	}
}

// Env devolve as variáveis de ambiente do contêiner como mapa.
func (i *Inspect) Env() map[string]string {
	m := map[string]string{}
	for _, kv := range i.Config.Env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func (c *Client) Inspect(ctx context.Context, nameOrID string) (*Inspect, error) {
	var out Inspect
	if err := c.do(ctx, "GET", "/containers/"+pathEsc(nameOrID)+"/json", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func pathEsc(s string) string {
	return strings.NewReplacer("/", "", "?", "", "#", "", " ", "").Replace(s)
}

// ---------------------------------------------------------------- exec

type ExecOptions struct {
	Cmd    []string
	Env    []string // "CHAVE=valor" (vai no corpo da API, não aparece na lista de processos do host)
	User   string
	Stdin  io.Reader // opcional; é fechado (meia-conexão) ao terminar
	Stdout io.Writer
	Stderr io.Writer
}

// Exec roda o comando dentro do contêiner e devolve o código de saída.
func (c *Client) Exec(ctx context.Context, container string, o ExecOptions) (int, error) {
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{"AttachStdin": o.Stdin != nil, "AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": o.Cmd, "Env": o.Env}
	if o.User != "" {
		body["User"] = o.User
	}
	if err := c.do(ctx, "POST", "/containers/"+pathEsc(container)+"/exec", body, &created); err != nil {
		return -1, err
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	payload := []byte(`{"Detach":false,"Tty":false}`)
	req := fmt.Sprintf("POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n", created.ID, len(payload))
	if _, err := conn.Write(append([]byte(req), payload...)); err != nil {
		return -1, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return -1, err
	}
	if resp.StatusCode != 101 && resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return -1, &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	if o.Stdin != nil {
		go func() {
			_, _ = io.Copy(conn, o.Stdin)
			if uc, ok := conn.(*net.UnixConn); ok {
				_ = uc.CloseWrite()
			}
		}()
	}
	if err := demux(br, o.Stdout, o.Stderr); err != nil && ctx.Err() == nil {
		return -1, err
	}
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	var ins struct {
		ExitCode int
		Running  bool
	}
	if err := c.do(ctx, "GET", "/exec/"+created.ID+"/json", nil, &ins); err != nil {
		return -1, err
	}
	return ins.ExitCode, nil
}

// demux separa o fluxo multiplexado do Docker (cabeçalho de 8 bytes: tipo, 3 zeros, tamanho big-endian).
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		var w io.Writer = io.Discard
		switch hdr[0] {
		case 1:
			if stdout != nil {
				w = stdout
			}
		case 2:
			if stderr != nil {
				w = stderr
			}
		}
		if _, err := io.CopyN(w, r, n); err != nil {
			return err
		}
	}
}

// ---------------------------------------------------------------- contêineres descartáveis

type CreateOptions struct {
	Image  string
	Env    []string
	Cmd    []string
	Memory int64 // bytes (0 = sem limite)
	Labels map[string]string
	// Contêiner permanente (0.0.65, servidor de banco criado na restauração em outro servidor). Vazios = descartável e sem rede.
	Name    string         // nome do contêiner
	Network string         // "" = sem rede ("none"); "bridge" = a rede padrão do Docker
	Ports   map[string]int // porta do contêiner ("3306/tcp") → porta publicada no servidor
	Binds   []string       // volumes ("nome:/var/lib/mysql")
	Restart string         // política de reinício ("unless-stopped")
}

func (c *Client) Create(ctx context.Context, o CreateOptions) (string, error) {
	network := o.Network
	if network == "" {
		network = "none"
	}
	host := map[string]any{"Memory": o.Memory, "AutoRemove": false, "NetworkMode": network}
	body := map[string]any{"Image": o.Image, "Env": o.Env, "Labels": o.Labels, "HostConfig": host}
	if len(o.Cmd) > 0 {
		body["Cmd"] = o.Cmd
	}
	if len(o.Binds) > 0 {
		host["Binds"] = o.Binds
	}
	if o.Restart != "" {
		host["RestartPolicy"] = map[string]any{"Name": o.Restart}
	}
	if len(o.Ports) > 0 {
		exposed, bind := map[string]any{}, map[string]any{}
		for cp, hp := range o.Ports {
			exposed[cp] = map[string]any{}
			bind[cp] = []map[string]string{{"HostPort": fmt.Sprint(hp)}}
		}
		body["ExposedPorts"], host["PortBindings"] = exposed, bind
	}
	path := "/containers/create"
	if o.Name != "" {
		path += "?name=" + url.QueryEscape(o.Name)
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.do(ctx, "POST", path, body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (c *Client) Start(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/containers/"+id+"/start", nil, nil)
}

// Remove apaga o contêiner (e seus volumes anônimos), mesmo em execução.
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/containers/"+id+"?force=true&v=true", nil, nil)
}

// RemoveVolume apaga um volume nomeado (já sem contêiner usando).
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.do(ctx, "DELETE", "/volumes/"+pathEsc(name), nil, nil)
}

// Pull baixa a imagem se ainda não existir localmente.
func (c *Client) Pull(ctx context.Context, image string) error {
	return c.PullProgress(ctx, image, nil)
}

// PullProgress é Pull informando o andamento (0.0.69): progress recebe os bytes já baixados e descompactados de todas as
// camadas e o total (o dobro do tamanho das camadas, que vão aparecendo durante o download). Imagem já presente: nada.
func (c *Client) PullProgress(ctx context.Context, image string, progress func(done, total int64)) error {
	if err := c.do(ctx, "GET", "/images/"+pathEsc(image)+"/json", nil, nil); err == nil {
		return nil
	}
	name, tag := image, "latest"
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		name, tag = image[:i], image[i+1:]
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://docker/images/create?fromImage="+name+"&tag="+tag, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	// o corpo é uma sequência de objetos JSON, um por evento, e só termina quando o download acaba
	return readPull(resp.Body, image, progress)
}

// pullEvent é um evento do download de uma imagem (POST /images/create).
type pullEvent struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Error    string `json:"error"`
	Progress struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
}

// readPull lê os eventos do download e soma o andamento das camadas: cada uma conta o que já foi baixado e o que já foi
// descompactado (o total de cada camada entra duas vezes).
func readPull(r io.Reader, image string, progress func(done, total int64)) error {
	type layer struct{ size, down, extr int64 }
	layers := map[string]*layer{}
	var order []string
	report := func() {
		if progress == nil {
			return
		}
		var done, total int64
		for _, id := range order {
			l := layers[id]
			done += min(l.down, l.size) + min(l.extr, l.size)
			total += 2 * l.size
		}
		progress(done, total)
	}
	dec := json.NewDecoder(r)
	for {
		var ev pullEvent
		if err := dec.Decode(&ev); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("falha ao baixar a imagem %s: %w", image, err)
		}
		if ev.Error != "" {
			return fmt.Errorf("falha ao baixar a imagem %s: %s", image, strings.TrimSpace(ev.Error))
		}
		if ev.ID == "" {
			continue
		}
		l := layers[ev.ID]
		if l == nil {
			l = &layer{}
			layers[ev.ID] = l
			order = append(order, ev.ID)
		}
		switch ev.Status {
		case "Downloading":
			if ev.Progress.Total > 0 {
				l.size = ev.Progress.Total
			}
			l.down = ev.Progress.Current
		case "Download complete", "Verifying Checksum":
			l.down = l.size
		case "Extracting":
			if ev.Progress.Total > 0 && l.size == 0 {
				l.size = ev.Progress.Total
			}
			l.down, l.extr = l.size, ev.Progress.Current
		case "Pull complete", "Already exists":
			l.down, l.extr = l.size, l.size
		default:
			continue
		}
		report()
	}
}
