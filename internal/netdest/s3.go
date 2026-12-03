package netdest

// Amazon S3 e compatíveis (MinIO, Wasabi, Backblaze B2, Cloudflare R2...). O agente fala direto com o bucket, com a
// chave de acesso do storage, assinando cada requisição com AWS Signature V4 (só biblioteca padrão). O envio é em
// partes (multipart) e cada parte vai assinada com o SHA-256 do próprio conteúdo: o serviço recusa a parte se o que
// chegou não confere, então não é preciso baixar o arquivo de volta para conferir (o que custaria tráfego de saída).
// "Renomear" e "link" são cópias feitas dentro do próprio serviço (nada passa de novo pela rede do agente).

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	TypeS3 = "s3"

	// VerifyParts: o próprio serviço confere o SHA-256 de cada parte ao receber (padrão no S3).
	VerifyParts = "parts"

	s3MinPart      = 16 << 20  // 16 MiB
	s3MaxCopy      = 5 << 30   // 5 GiB: acima disso a cópia é em partes
	s3CopyPart     = 1 << 30   // 1 GiB por parte na cópia em partes
	s3MaxBuffered  = 128 << 20 // memória máxima em partes sendo enviadas ao mesmo tempo (0.0.48: 64 MiB deixava os arquivos acima de 16 GB, de partes de 64 MiB, subindo uma parte por vez)
	s3EmptySHA     = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	s3VerifiedBy   = "s3-sha256"
	s3DefaultRegio = "us-east-1"
)

var (
	s3BucketRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{1,61}[a-z0-9]$`)
	s3RegionRE = regexp.MustCompile(`^[a-z0-9][a-z0-9\-]{1,30}[a-z0-9]$`)
	s3ClassRE  = regexp.MustCompile(`^[A-Z_]{0,40}$`)
)

// normalizeS3 confere a configuração do S3: bucket, região, chave e (opcional) o endereço de um serviço compatível.
func (c *Config) normalizeS3(needLoc bool) error {
	c.Bucket = strings.TrimSpace(c.Bucket)
	c.Region = strings.ToLower(strings.TrimSpace(c.Region))
	c.StorageClass = strings.ToUpper(strings.TrimSpace(c.StorageClass))
	c.Share, c.Export, c.Domain, c.PrivateKey, c.Path, c.UID, c.GID = "", "", "", "", "", nil, nil
	h := strings.TrimSpace(c.Host)
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	c.Host = strings.TrimRight(h, "/")
	if c.Host != "" && !hostRE.MatchString(c.Host) {
		return errors.New("endereço do serviço inválido: informe só o nome ou IP (ex.: s3.wasabisys.com), sem protocolo nem caminho; para a AWS deixe vazio")
	}
	if strings.HasSuffix(c.Host, ".amazonaws.com") && !strings.HasPrefix(c.Host, "s3") {
		return errors.New("endereço da AWS inválido: deixe o campo vazio (o Coruja monta o endereço pela região)")
	}
	// na AWS a região é descoberta sozinha para cada bucket (vazia = automática); nos compatíveis, us-east-1 serve na
	// maioria (MinIO, SeaweedFS); B2 e Wasabi usam a região do endereço
	if c.Region == "" && c.Host != "" {
		c.Region = s3DefaultRegio
	}
	if c.Region != "" && !s3RegionRE.MatchString(c.Region) {
		return errors.New("região inválida (ex.: us-east-1, sa-east-1)")
	}
	if needLoc || c.Bucket != "" {
		if !s3BucketRE.MatchString(c.Bucket) || strings.Contains(c.Bucket, "..") {
			return errors.New("escolha o bucket: 3 a 63 caracteres, só letras minúsculas, números, pontos e hífens")
		}
	}
	if !s3ClassRE.MatchString(c.StorageClass) {
		return errors.New("classe de armazenamento inválida")
	}
	switch c.StorageClass {
	case "GLACIER", "DEEP_ARCHIVE":
		return errors.New("as classes Glacier e Deep Archive não servem para backups do Coruja (a leitura não é imediata e a restauração não funcionaria); use STANDARD, STANDARD_IA, ONEZONE_IA, INTELLIGENT_TIERING ou GLACIER_IR")
	}
	if c.Port < 0 || c.Port > 65535 {
		return errors.New("porta inválida")
	}
	if c.TLS != "" && c.TLS != TLSNone {
		c.TLS = ""
	}
	if c.Host == "" {
		c.Port, c.TLS, c.SkipVerify, c.PathStyle = 0, "", false, false // AWS: sempre HTTPS no endereço oficial
	}
	if c.User == "" && needLoc {
		return errors.New("informe o Access Key ID")
	}
	if c.User != "" && (c.Password == "" || strings.ContainsAny(c.User+c.Password, " \t")) {
		return errors.New("informe o Access Key ID e o Secret Access Key")
	}
	if c.Verify == "" || c.Verify == VerifySize {
		c.Verify = VerifyParts
	}
	if c.Verify != VerifyParts && c.Verify != VerifyFull {
		return errors.New("modo de conferência inválido")
	}
	return nil
}

func (c Config) s3Label() string {
	where := "AWS"
	if c.Region != "" {
		where += " " + c.Region
	}
	if c.Host != "" {
		where = c.Host
	}
	p := c.Bucket
	if c.BasePath != "" {
		p += "/" + c.BasePath
	}
	return "s3://" + p + " (" + where + ")"
}

// ------------------------------------------------------------------ cliente

type s3Conn struct {
	c      Config
	ctx    context.Context
	hc     *http.Client
	scheme string
	host   string // host[:porta] de quem recebe as requisições
	path   bool   // path-style: /bucket/chave
	now    func() time.Time
}

// s3Transport é compartilhado: as conexões são reaproveitadas entre envios.
var (
	s3TrMu sync.Mutex
	s3Tr   = map[bool]*http.Transport{}
)

func s3Transport(skip bool) *http.Transport {
	s3TrMu.Lock()
	defer s3TrMu.Unlock()
	if t := s3Tr[skip]; t != nil {
		return t
	}
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   dialTimeout,
		ResponseHeaderTimeout: 2 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: skip}, //nolint:gosec // opção explícita do usuário
	}
	s3Tr[skip] = t
	return t
}

func dialS3(ctx context.Context, c Config) (Conn, error) {
	if c.Host == "" && c.Bucket != "" && c.Region == "" { // AWS com região automática: pergunta ao S3
		r, err := s3BucketRegion(ctx, c)
		if err != nil {
			return nil, err
		}
		c.Region = r
	}
	if c.Region == "" {
		c.Region = s3DefaultRegio
	}
	s := &s3Conn{c: c, ctx: ctx, hc: &http.Client{Transport: s3Transport(c.SkipVerify)}, scheme: "https", now: time.Now}
	if c.TLS == TLSNone {
		s.scheme = "http"
	}
	switch {
	case c.Host == "" && c.Bucket == "": // sem bucket: só a lista de buckets da conta
		s.host, s.path = "s3."+c.Region+".amazonaws.com", true
	case c.Host == "":
		// AWS: virtual-hosted (bucket.s3.região.amazonaws.com); bucket com ponto quebraria o certificado → path-style
		if strings.Contains(c.Bucket, ".") {
			s.host, s.path = "s3."+c.Region+".amazonaws.com", true
		} else {
			s.host = c.Bucket + ".s3." + c.Region + ".amazonaws.com"
		}
	default:
		s.host = c.Host
		if c.Port != 0 {
			s.host = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
		}
		s.path = true
		if !c.PathStyle && c.Bucket != "" && !strings.Contains(c.Bucket, ".") && looksVirtualHosted(c.Host) {
			s.host, s.path = c.Bucket+"."+s.host, false
		}
	}
	return s, nil
}

// looksVirtualHosted: provedores que preferem bucket.endereço (Wasabi, B2, R2 aceitam os dois; MinIO local, só path).
func looksVirtualHosted(host string) bool {
	return strings.HasSuffix(host, ".wasabisys.com") || strings.HasSuffix(host, ".backblazeb2.com") || strings.HasSuffix(host, ".digitaloceanspaces.com")
}

// key monta a chave do objeto: pasta base + dir + nome.
func (s *s3Conn) key(dir, name string) string {
	return strings.TrimPrefix(path.Join(s.c.BasePath, dir, name), "/")
}

// prefix é a "pasta" no bucket, terminada em "/" (vazia = raiz).
func (s *s3Conn) prefix(dir string) string {
	p := strings.Trim(path.Join(s.c.BasePath, dir), "/")
	if p == "" || p == "." {
		return ""
	}
	return p + "/"
}

func s3Escape(p string, slash bool) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		ch := p[i]
		if ('A' <= ch && ch <= 'Z') || ('a' <= ch && ch <= 'z') || ('0' <= ch && ch <= '9') || ch == '-' || ch == '.' || ch == '_' || ch == '~' || (slash && ch == '/') {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func (s *s3Conn) objectPath(key string) string {
	if s.c.Bucket == "" {
		return "/"
	}
	if s.path {
		if key == "" {
			return "/" + s.c.Bucket
		}
		return "/" + s.c.Bucket + "/" + s3Escape(key, true)
	}
	return "/" + s3Escape(key, true)
}

func hmacSHA(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// sign assina a requisição (AWS Signature V4). payloadHash é o SHA-256 (hex) do corpo.
func (s *s3Conn) sign(req *http.Request, payloadHash string) {
	t := s.now().UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Host = req.URL.Host
	// cabeçalhos assinados: host e todos os x-amz-* e content-md5/content-type presentes
	hdrs := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") || lk == "content-md5" || lk == "content-type" {
			hdrs[lk] = strings.TrimSpace(strings.Join(v, ","))
		}
	}
	names := make([]string, 0, len(hdrs))
	for k := range hdrs {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k + ":" + hdrs[k] + "\n")
	}
	signed := strings.Join(names, ";")
	// consulta canônica: chaves e valores codificados, em ordem
	q := req.URL.Query()
	qk := make([]string, 0, len(q))
	for k := range q {
		qk = append(qk, k)
	}
	sort.Strings(qk)
	var cq []string
	for _, k := range qk {
		vs := q[k]
		sort.Strings(vs)
		for _, v := range vs {
			cq = append(cq, s3Escape(k, false)+"="+s3Escape(v, false))
		}
	}
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), strings.Join(cq, "&"), ch.String(), signed, payloadHash}, "\n")
	scope := day + "/" + s.c.Region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	k := hmacSHA([]byte("AWS4"+s.c.Password), day)
	k = hmacSHA(k, s.c.Region)
	k = hmacSHA(k, "s3")
	k = hmacSHA(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.c.User+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

// s3Error é a resposta de erro do serviço.
type s3Error struct {
	Op      string // o que estava sendo feito, com a permissão do IAM (para a mensagem de acesso negado)
	Status  int
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
	Region  string `xml:"Region"`
}

func (e *s3Error) Error() string {
	if m := s3Explain(e); m != "" {
		return m
	}
	if e.Code == "" {
		return fmt.Sprintf("o serviço S3 respondeu HTTP %d", e.Status)
	}
	return e.Code + ": " + e.Message
}

// s3Explain traduz os erros mais comuns para a pessoa.
func s3Explain(e *s3Error) string {
	switch e.Code {
	case "InvalidAccessKeyId":
		return "o Access Key ID não existe (confira a chave; ela pode ter sido apagada ou desativada no IAM)"
	case "SignatureDoesNotMatch":
		return "o Secret Access Key não confere com o Access Key ID (confira o segredo)"
	case "AccessDenied":
		if e.Op != "" {
			return "acesso negado pelo S3: a chave não tem permissão para " + e.Op + " (confira a política do usuário IAM: ela precisa estar anexada ao usuário da chave e citar este bucket; e a chave precisa ser da mesma conta AWS do bucket)"
		}
		return "acesso negado pelo S3: a chave não tem permissão para esta operação neste bucket (confira a política do usuário IAM)"
	case "NoSuchBucket":
		return "o bucket não existe (confira o nome e a região)"
	case "AuthorizationHeaderMalformed", "PermanentRedirect", "IllegalLocationConstraintException":
		if e.Region != "" {
			return "o bucket está em outra região: " + e.Region + " (corrija a região do storage)"
		}
		return "região errada para este bucket (corrija a região do storage): " + e.Message
	case "RequestTimeTooSkewed":
		return "o relógio da máquina do agente está errado (diferença grande para o horário do S3); acerte a hora (NTP)"
	case "XAmzContentSHA256Mismatch", "BadDigest", "InvalidDigest":
		return "o conteúdo chegou ao S3 diferente do enviado (parte recusada pela conferência do SHA-256)"
	case "NoSuchUpload":
		return "o envio em partes expirou ou foi cancelado no S3"
	case "InvalidStorageClass":
		return "o serviço não aceita essa classe de armazenamento"
	case "QuotaExceeded", "StorageQuotaExceeded":
		return "a cota do storage acabou"
	}
	if e.Status == http.StatusMovedPermanently || e.Status == http.StatusBadRequest && e.Region != "" {
		return "o bucket está em outra região" + s3paren(e.Region) + " (corrija a região do storage)"
	}
	if e.Status == http.StatusForbidden && e.Code == "" {
		return "acesso negado pelo S3 (chave, segredo ou permissões)"
	}
	if e.Status == http.StatusNotFound && e.Code == "" {
		return "não encontrado no S3"
	}
	return ""
}

func s3paren(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

var errS3NotFound = errors.New("não encontrado no S3")

// do envia uma requisição assinada. body pode ser nil; payloadHash vazio = corpo vazio.
func (s *s3Conn) do(ctx context.Context, method, key string, q url.Values, hdr http.Header, body []byte) (*http.Response, error) {
	if ctx == nil {
		ctx = s.ctx
	}
	u := &url.URL{Scheme: s.scheme, Host: s.host, Path: "", RawPath: ""}
	u.RawPath = s.objectPath(key)
	u.Path, _ = url.PathUnescape(u.RawPath)
	if q != nil {
		u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	}
	var rd io.Reader
	hash := s3EmptySHA
	if body != nil {
		rd = bytes.NewReader(body)
		sum := sha256.Sum256(body)
		hash = hex.EncodeToString(sum[:])
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	req.URL.RawPath = u.RawPath
	for k, v := range hdr {
		req.Header[k] = v
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	s.sign(req, hash)
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, s3NetErr(err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		e := &s3Error{Status: resp.StatusCode, Op: s3Op(method, key, q, s.c.Bucket)}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = xml.Unmarshal(data, e)
		if e.Region == "" {
			e.Region = resp.Header.Get("x-amz-bucket-region")
		}
		if resp.StatusCode == http.StatusNotFound && (e.Code == "" || e.Code == "NoSuchKey") {
			return nil, errS3NotFound
		}
		return nil, e
	}
	return resp, nil
}

func s3NetErr(err error) error {
	m := err.Error()
	var dns *net.DNSError
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &dns):
		return errors.New("o endereço do serviço S3 não foi encontrado no DNS (confira o endereço ou a região)")
	case strings.Contains(m, "connection refused"):
		return errors.New("o serviço S3 recusou a conexão (endereço ou porta errados)")
	case strings.Contains(m, "x509") || strings.Contains(m, "certificate"):
		return fmt.Errorf("certificado HTTPS do serviço não confiável (marque \"aceitar certificado não confiável\" se for o seu MinIO): %w", err)
	case strings.Contains(m, "timeout") || strings.Contains(m, "deadline"):
		return fmt.Errorf("o serviço S3 não respondeu a tempo: %w", err)
	}
	return err
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
}

// bodyError: CompleteMultipartUpload e CopyObject podem responder 200 com um erro no corpo.
func bodyError(resp *http.Response) error {
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if bytes.Contains(data, []byte("<Error>")) {
		e := &s3Error{Status: resp.StatusCode}
		_ = xml.Unmarshal(data, e)
		return e
	}
	return nil
}

func (s *s3Conn) MkdirAll(string) error { return nil } // no S3 as "pastas" são só prefixos

func (s *s3Conn) Close() error { return nil }

func (s *s3Conn) commonHeaders() http.Header {
	h := http.Header{}
	if s.c.StorageClass != "" && s.c.StorageClass != "STANDARD" {
		h.Set("x-amz-storage-class", s.c.StorageClass)
	}
	return h
}

func md5b64(b []byte) string {
	sum := md5.Sum(b) //nolint:gosec // Content-MD5 é exigência do protocolo, não segurança
	return base64.StdEncoding.EncodeToString(sum[:])
}

// partSize cresce com o número da parte para caber em 10.000 partes (até ~5 TB por arquivo).
func partSize(n int) int {
	switch {
	case n <= 1000:
		return s3MinPart
	case n <= 2000:
		return 64 << 20
	case n <= 5000:
		return 256 << 20
	}
	return 1 << 30
}

// Write envia r para dir/name. Arquivo pequeno vai num PUT só; maior vai em partes, várias ao mesmo tempo (limitadas
// por memória), cada uma assinada com o SHA-256 do próprio conteúdo.
func (s *s3Conn) Write(ctx context.Context, dir, name string, r io.Reader) error {
	key := s.key(dir, name)
	first := make([]byte, s3MinPart)
	n, err := io.ReadFull(r, first)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		h := s.commonHeaders()
		h.Set("Content-MD5", md5b64(first[:n]))
		h.Set("Content-Type", "application/octet-stream")
		resp, err := s.do(ctx, http.MethodPut, key, nil, h, first[:n])
		if err != nil {
			return err
		}
		drain(resp)
		return nil
	}
	if err != nil {
		return err
	}
	h := s.commonHeaders()
	h.Set("Content-Type", "application/octet-stream")
	resp, err := s.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, h, nil)
	if err != nil {
		return err
	}
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&init)
	resp.Body.Close()
	if err != nil || init.UploadID == "" {
		return errors.New("o S3 não iniciou o envio em partes")
	}
	abort := func() {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if r, err := s.do(actx, http.MethodDelete, key, url.Values{"uploadId": {init.UploadID}}, nil, nil); err == nil {
			drain(r)
		}
	}
	var (
		mu       sync.Mutex
		etags    = map[int]string{}
		firstErr error
		wg       sync.WaitGroup
	)
	sem := make(chan struct{}, s3MaxBuffered>>20) // fichas de 1 MiB: limita a memória das partes em voo
	tokens := func(data []byte) int { return max(1, min(len(data)>>20, cap(sem))) }
	acquire := func(data []byte) {
		for i := 0; i < tokens(data); i++ {
			sem <- struct{}{}
		}
	}
	upload := func(num int, data []byte) {
		defer wg.Done()
		defer func() {
			for i := 0; i < tokens(data); i++ {
				<-sem
			}
		}()
		var etag string
		var err error
		for attempt := 0; attempt < 3; attempt++ {
			hh := http.Header{}
			hh.Set("Content-MD5", md5b64(data))
			var resp *http.Response
			resp, err = s.do(ctx, http.MethodPut, key, url.Values{"partNumber": {strconv.Itoa(num)}, "uploadId": {init.UploadID}}, hh, data)
			if err == nil {
				etag = resp.Header.Get("ETag")
				drain(resp)
				break
			}
			var e *s3Error
			if ctx.Err() != nil || (errors.As(err, &e) && e.Status < 500) {
				break // erro definitivo (permissão, conteúdo recusado): não adianta repetir
			}
			time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("parte %d: %w", num, err)
		}
		etags[num] = etag
	}
	failed := func() error { mu.Lock(); defer mu.Unlock(); return firstErr }
	data, num := first[:n], 1
	for failed() == nil {
		acquire(data)
		wg.Add(1)
		go upload(num, data)
		num++
		if num > 10000 {
			wg.Wait()
			abort()
			return errors.New("arquivo grande demais para o S3 (mais de 10.000 partes)")
		}
		buf := make([]byte, partSize(num))
		m, rerr := io.ReadFull(r, buf)
		if rerr == io.EOF {
			break
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF {
			wg.Wait()
			abort()
			return rerr
		}
		data = buf[:m]
		if rerr == io.ErrUnexpectedEOF { // última parte (menor)
			acquire(data)
			wg.Add(1)
			go upload(num, data)
			break
		}
	}
	wg.Wait()
	if err := failed(); err != nil {
		abort()
		return err
	}
	if ctx.Err() != nil {
		abort()
		return ctx.Err()
	}
	var xb bytes.Buffer
	xb.WriteString("<CompleteMultipartUpload>")
	nums := make([]int, 0, len(etags))
	for k := range etags {
		nums = append(nums, k)
	}
	sort.Ints(nums)
	for _, k := range nums {
		fmt.Fprintf(&xb, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", k, xmlEscape(etags[k]))
	}
	xb.WriteString("</CompleteMultipartUpload>")
	resp, err = s.do(ctx, http.MethodPost, key, url.Values{"uploadId": {init.UploadID}}, http.Header{"Content-Type": {"application/xml"}}, xb.Bytes())
	if err != nil {
		abort()
		return err
	}
	if err := bodyError(resp); err != nil {
		abort()
		return err
	}
	return nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// s3Reader lê um objeto; Seek antes ou durante a leitura reabre a partir do ponto (cabeçalho Range), para a restauração
// seletiva ler só o trecho necessário.
type s3Reader struct {
	s    *s3Conn
	ctx  context.Context
	key  string
	body io.ReadCloser
	off  int64
}

func (r *s3Reader) open() error {
	h := http.Header{}
	if r.off > 0 {
		h.Set("Range", "bytes="+strconv.FormatInt(r.off, 10)+"-")
	}
	resp, err := r.s.do(r.ctx, http.MethodGet, r.key, nil, h, nil)
	if err != nil {
		return err
	}
	if r.off > 0 && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return errors.New("o serviço S3 não aceitou leitura parcial (Range)")
	}
	r.body = resp.Body
	return nil
}

func (r *s3Reader) Read(p []byte) (int, error) {
	if r.body == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.body.Read(p)
	r.off += int64(n)
	return n, err
}

func (r *s3Reader) Seek(off int64, whence int) (int64, error) {
	if whence != io.SeekStart || off < 0 {
		return r.off, errors.New("posicionamento não suportado")
	}
	if r.body != nil {
		r.body.Close()
		r.body = nil
	}
	r.off = off
	return off, nil
}

func (r *s3Reader) Close() error {
	if r.body != nil {
		return r.body.Close()
	}
	return nil
}

func (s *s3Conn) Open(ctx context.Context, dir, name string) (io.ReadCloser, error) {
	r := &s3Reader{s: s, ctx: ctx, key: s.key(dir, name)}
	if err := r.open(); err != nil { // já confere que o objeto existe
		return nil, err
	}
	return r, nil
}

func (s *s3Conn) Size(dir, name string) (int64, error) {
	resp, err := s.do(s.ctx, http.MethodHead, s.key(dir, name), nil, nil, nil)
	if err != nil {
		return 0, err
	}
	drain(resp)
	return resp.ContentLength, nil
}

type s3List struct {
	Contents []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
	Prefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
	Truncated bool   `xml:"IsTruncated"`
	Next      string `xml:"NextContinuationToken"`
}

// list percorre todas as páginas de ListObjectsV2.
func (s *s3Conn) list(prefix, delim string, each func(*s3List)) error {
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {"1000"}}
		if delim != "" {
			q.Set("delimiter", delim)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.do(s.ctx, http.MethodGet, "", q, nil, nil)
		if err != nil {
			return err
		}
		var l s3List
		err = xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&l)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("listagem do S3 ilegível: %w", err)
		}
		each(&l)
		if !l.Truncated || l.Next == "" {
			return nil
		}
		token = l.Next
	}
}

func (s *s3Conn) List(dir string) ([]File, error) {
	pfx := s.prefix(dir)
	out := []File{}
	err := s.list(pfx, "/", func(l *s3List) {
		for _, o := range l.Contents {
			name := strings.TrimPrefix(o.Key, pfx)
			if name == "" || strings.Contains(name, "/") {
				continue
			}
			t, _ := time.Parse(time.RFC3339, o.LastModified)
			out = append(out, File{Name: name, Size: o.Size, Modified: t})
		}
	})
	return out, err
}

func (s *s3Conn) Dirs(dir string) ([]string, error) {
	pfx := s.prefix(dir)
	out := []string{}
	err := s.list(pfx, "/", func(l *s3List) {
		for _, p := range l.Prefixes {
			if n := strings.TrimSuffix(strings.TrimPrefix(p.Prefix, pfx), "/"); n != "" {
				out = append(out, n)
			}
		}
	})
	return out, err
}

// copy copia um objeto dentro do serviço (sem passar pela rede do agente). Acima de 5 GiB, em partes.
func (s *s3Conn) copy(fromKey, toKey string) error {
	size, err := s.sizeKey(fromKey)
	if err != nil {
		return err
	}
	src := "/" + s.c.Bucket + "/" + s3Escape(fromKey, true)
	if size <= s3MaxCopy {
		h := s.commonHeaders()
		h.Set("x-amz-copy-source", src)
		resp, err := s.do(s.ctx, http.MethodPut, toKey, nil, h, nil)
		if err != nil {
			return err
		}
		return bodyError(resp)
	}
	resp, err := s.do(s.ctx, http.MethodPost, toKey, url.Values{"uploads": {""}}, s.commonHeaders(), nil)
	if err != nil {
		return err
	}
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&init)
	resp.Body.Close()
	if err != nil || init.UploadID == "" {
		return errors.New("o S3 não iniciou a cópia em partes")
	}
	var xb bytes.Buffer
	xb.WriteString("<CompleteMultipartUpload>")
	for i, off := 1, int64(0); off < size; i, off = i+1, off+s3CopyPart {
		end := min(off+s3CopyPart, size) - 1
		h := http.Header{}
		h.Set("x-amz-copy-source", src)
		h.Set("x-amz-copy-source-range", fmt.Sprintf("bytes=%d-%d", off, end))
		resp, err := s.do(s.ctx, http.MethodPut, toKey, url.Values{"partNumber": {strconv.Itoa(i)}, "uploadId": {init.UploadID}}, h, nil)
		if err != nil {
			s.abortUpload(toKey, init.UploadID)
			return err
		}
		var pr struct {
			ETag string `xml:"ETag"`
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&pr)
		resp.Body.Close()
		if err != nil || pr.ETag == "" {
			s.abortUpload(toKey, init.UploadID)
			return errors.New("o S3 recusou uma parte da cópia")
		}
		fmt.Fprintf(&xb, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", i, xmlEscape(pr.ETag))
	}
	xb.WriteString("</CompleteMultipartUpload>")
	resp, err = s.do(s.ctx, http.MethodPost, toKey, url.Values{"uploadId": {init.UploadID}}, http.Header{"Content-Type": {"application/xml"}}, xb.Bytes())
	if err != nil {
		s.abortUpload(toKey, init.UploadID)
		return err
	}
	return bodyError(resp)
}

func (s *s3Conn) abortUpload(key, id string) {
	if r, err := s.do(context.WithoutCancel(s.ctx), http.MethodDelete, key, url.Values{"uploadId": {id}}, nil, nil); err == nil {
		drain(r)
	}
}

func (s *s3Conn) sizeKey(key string) (int64, error) {
	resp, err := s.do(s.ctx, http.MethodHead, key, nil, nil, nil)
	if err != nil {
		return 0, err
	}
	drain(resp)
	return resp.ContentLength, nil
}

// Rename = cópia no serviço + exclusão do original.
func (s *s3Conn) Rename(dir, from, to string) error {
	if err := s.copy(s.key(dir, from), s.key(dir, to)); err != nil {
		return err
	}
	return s.Remove(dir, from)
}

// Link (formato "pasta aberta"): o arquivo que não mudou é copiado dentro do serviço, sem enviar de novo.
func (s *s3Conn) Link(from, to string) error {
	return s.copy(s.key("", from), s.key("", to))
}

func (s *s3Conn) Remove(dir, name string) error {
	resp, err := s.do(s.ctx, http.MethodDelete, s.key(dir, name), nil, nil, nil)
	if errors.Is(err, errS3NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	drain(resp)
	return nil
}

func (s *s3Conn) RemoveAll(dir string) error {
	pfx := s.prefix(dir)
	if pfx == "" {
		return errors.New("recusado: apagar a raiz do bucket")
	}
	var keys []string
	if err := s.list(pfx, "", func(l *s3List) {
		for _, o := range l.Contents {
			keys = append(keys, o.Key)
		}
	}); err != nil {
		return err
	}
	for _, k := range keys {
		resp, err := s.do(s.ctx, http.MethodDelete, k, nil, nil, nil)
		if err != nil && !errors.Is(err, errS3NotFound) {
			return err
		}
		if resp != nil {
			drain(resp)
		}
	}
	return nil
}

// verifiesParts: o envio já foi conferido parte a parte pelo próprio serviço (SHA-256 assinado + Content-MD5).
func (s *s3Conn) verifiesParts() bool { return true }

// testS3Access confere a chave. Sem bucket (cadastro do storage), lista os buckets que ela enxerga; com bucket, lista o
// bucket (sem gravar nada).
func testS3Access(ctx context.Context, c Config) (AccessResult, error) {
	var out AccessResult
	if c.Bucket == "" {
		names, err := s3Buckets(ctx, c)
		if errors.Is(err, errS3NoList) {
			out.Detail = errS3NoList.Error()
			out.Shares = []string{}
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out.Shares = names
		out.Detail = fmt.Sprintf("chave aceita; %d bucket(s) visível(is)", len(names))
		return out, nil
	}
	conn, err := dialS3(ctx, c)
	if err != nil {
		return out, err
	}
	s := conn.(*s3Conn)
	resp, err := s.do(ctx, http.MethodGet, "", url.Values{"list-type": {"2"}, "max-keys": {"1"}}, nil, nil)
	if err != nil {
		return out, err
	}
	drain(resp)
	out.Detail = fmt.Sprintf("chave aceita; bucket %s acessível (%s)", c.Bucket, map[bool]string{true: "AWS " + s.c.Region, false: c.Host}[c.Host == ""])
	out.Shares = []string{c.Bucket}
	return out, nil
}

// s3Regions guarda a região descoberta de cada bucket da AWS.
var (
	s3RegMu sync.Mutex
	s3Reg   = map[string]string{}
)

// s3BucketRegion descobre a região de um bucket da AWS: o S3 informa no cabeçalho x-amz-bucket-region, mesmo numa
// resposta de acesso negado ou de redirecionamento, sem precisar de credenciais.
func s3BucketRegion(ctx context.Context, c Config) (string, error) {
	s3RegMu.Lock()
	r, ok := s3Reg[c.Bucket]
	s3RegMu.Unlock()
	if ok {
		return r, nil
	}
	u := "https://" + c.Bucket + ".s3.amazonaws.com/"
	if strings.Contains(c.Bucket, ".") {
		u = "https://s3.amazonaws.com/" + c.Bucket
	}
	rctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodHead, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := (&http.Client{Transport: s3Transport(false), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return "", s3NetErr(err)
	}
	drain(resp)
	r = resp.Header.Get("x-amz-bucket-region")
	if r == "" {
		if resp.StatusCode == http.StatusNotFound {
			return "", errors.New("o bucket " + c.Bucket + " não existe na AWS (confira o nome)")
		}
		return "", fmt.Errorf("não foi possível descobrir a região do bucket %s (HTTP %d)", c.Bucket, resp.StatusCode)
	}
	s3RegMu.Lock()
	s3Reg[c.Bucket] = r
	s3RegMu.Unlock()
	return r, nil
}

// s3Buckets lista os buckets que a chave enxerga (ListBuckets). Sem a permissão s3:ListAllMyBuckets, devolve
// errS3NoList: a chave vale, mas o bucket tem de ser digitado.
var errS3NoList = errors.New("chave aceita, mas sem permissão para listar os buckets (s3:ListAllMyBuckets): digite o nome do bucket no job")

func s3Buckets(ctx context.Context, c Config) ([]string, error) {
	c.Bucket = ""
	conn, err := dialS3(ctx, c)
	if err != nil {
		return nil, err
	}
	s := conn.(*s3Conn)
	resp, err := s.do(ctx, http.MethodGet, "", nil, nil, nil)
	var e *s3Error
	if errors.As(err, &e) && e.Code == "AccessDenied" {
		return nil, errS3NoList
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var l struct {
		Buckets []struct {
			Name string `xml:"Name"`
		} `xml:"Buckets>Bucket"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&l); err != nil {
		return nil, fmt.Errorf("lista de buckets ilegível: %w", err)
	}
	out := []string{}
	for _, b := range l.Buckets {
		out = append(out, b.Name)
	}
	sort.Strings(out)
	return out, nil
}

// s3Op descreve a operação e a permissão do IAM que ela exige.
func s3Op(method, key string, q url.Values, bucket string) string {
	b := "o bucket " + bucket
	switch {
	case bucket == "":
		return "listar os buckets da conta (s3:ListAllMyBuckets)"
	case method == http.MethodGet && key == "":
		return "listar " + b + " (s3:ListBucket)"
	case method == http.MethodGet || method == http.MethodHead:
		return "ler arquivos em " + b + " (s3:GetObject)"
	case method == http.MethodDelete && q.Has("uploadId"):
		return "cancelar envios em partes em " + b + " (s3:AbortMultipartUpload)"
	case method == http.MethodDelete:
		return "apagar arquivos em " + b + " (s3:DeleteObject; a retenção precisa disso)"
	}
	return "gravar em " + b + " (s3:PutObject)"
}
