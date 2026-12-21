package notify

// Remetentes centralizados (0.0.43): um servidor SMTP e um bot do Telegram para o sistema inteiro, cifrados na
// configuração. Os canais (listas de destinatários) só dizem para quem vai: e-mail = endereços; Telegram = quais
// destinatários do bot.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

const (
	KeyMail     = "notify.mail"
	KeyTelegram = "notify.telegram"
)

// TgRecipient é um destinatário do bot: um usuário, grupo ou canal do Telegram, com um nome para reconhecer.
type TgRecipient struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	ChatID string `json:"chat_id"`
}

// TelegramBot é o bot do sistema e os destinatários dele.
type TelegramBot struct {
	Token      string        `json:"token"`
	Recipients []TgRecipient `json:"recipients,omitempty"` // até a 0.0.51; agora cada destinatário tem os próprios IDs
}

// Recipient devolve o destinatário pelo id.
func (b TelegramBot) Recipient(id string) (TgRecipient, bool) {
	for _, r := range b.Recipients {
		if r.ID == id {
			return r, true
		}
	}
	return TgRecipient{}, false
}

// EmailList é a configuração de um canal de e-mail: os endereços.
type EmailList struct {
	To []string `json:"to"`
}

// TelegramList é a configuração de um canal do Telegram: quais destinatários do bot.
type TelegramList struct {
	Recipients []string `json:"recipients"`
}

// ------------------------------------------------------------------ leitura e gravação

func loadSealed(ctx context.Context, st *store.Store, box *secrets.Box, key string, dst any) (bool, error) {
	m, err := st.GetSettings(ctx, key)
	if err != nil {
		return false, err
	}
	if m[key] == "" {
		return false, nil
	}
	plain, err := box.Open(m[key])
	if err != nil {
		return false, errors.New("não foi possível ler a configuração do remetente (chave de criptografia diferente?)")
	}
	return true, json.Unmarshal([]byte(plain), dst)
}

// Tipos de remetente (0.0.83).
const (
	SenderMail     = "mail"
	SenderTelegram = "telegram"
)

// keyOf é a chave de settings em que o padrão de cada tipo fica espelhado (o formato até a 0.0.82).
func keyOf(kind string) string {
	if kind == SenderMail {
		return KeyMail
	}
	return KeyTelegram
}

// DefaultName é o nome dado ao SMTP e ao bot que vieram de antes dos vários remetentes.
func DefaultName(kind string) string {
	if kind == SenderMail {
		return "SMTP principal"
	}
	return "Bot principal"
}

// loadSender lê a configuração de um remetente (id 0 = o padrão do tipo). Sem nenhum remetente na tabela (banco antes
// da conversão), lê o formato antigo em settings. Devolve o nome e se achou.
//
// team (0.0.90): a equipe de quem manda. Um remetente escolhido só vale se for dela ou do sistema; sem escolha, vale o
// padrão da equipe e, se ela não tiver, o padrão do sistema. Um remetente de outra equipe nunca é usado.
func loadSender(ctx context.Context, st *store.Store, box *secrets.Box, kind string, team, id int64, dst any) (string, bool, error) {
	var x *store.Sender
	var err error
	if id > 0 {
		if x, err = st.GetSender(ctx, id); err == nil && (x.Kind != kind || (team != anyTeam && x.TeamID != 0 && x.TeamID != team)) {
			err = store.ErrNotFound
		}
	}
	if id <= 0 || errors.Is(err, store.ErrNotFound) { // sem escolha (ou o escolhido sumiu): o padrão da equipe ou o do sistema
		x, err = st.TeamDefaultSender(ctx, max(team, 0), kind)
		if team > 0 && errors.Is(err, store.ErrNotFound) {
			x, err = st.DefaultSender(ctx, kind)
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		ok, err := loadSealed(ctx, st, box, keyOf(kind), dst)
		return DefaultName(kind), ok, err
	}
	if err != nil {
		return "", false, err
	}
	plain, err := box.Open(x.Config)
	if err != nil {
		return x.Name, false, errors.New("não foi possível ler a configuração do remetente (chave de criptografia diferente?)")
	}
	return x.Name, true, json.Unmarshal([]byte(plain), dst)
}

// LoadMail lê o remetente de e-mail padrão (ok=false: não configurado). É o das mensagens do sistema (2FA).
func LoadMail(ctx context.Context, st *store.Store, box *secrets.Box) (EmailConfig, bool, error) {
	c, _, ok, err := LoadMailID(ctx, st, box, 0)
	return c, ok, err
}

// anyTeam: ler exatamente o remetente pedido, de qualquer equipe (a tela de remetentes, que já conferiu o escopo).
const anyTeam = -1

// LoadMailID lê um remetente de e-mail pelo id, de qualquer equipe (0 = o padrão do sistema; um que não existe mais
// também cai nele) e o nome dele. É o das telas, que já conferiram que a pessoa vê o remetente; o envio usa LoadMailIn.
func LoadMailID(ctx context.Context, st *store.Store, box *secrets.Box, id int64) (EmailConfig, string, bool, error) {
	return LoadMailIn(ctx, st, box, anyTeam, id)
}

// LoadMailIn é o LoadMailID de quem é de uma equipe (0.0.90): o escolhido (da equipe ou do sistema), senão o padrão da
// equipe, senão o do sistema.
func LoadMailIn(ctx context.Context, st *store.Store, box *secrets.Box, team, id int64) (EmailConfig, string, bool, error) {
	var c EmailConfig
	name, ok, err := loadSender(ctx, st, box, SenderMail, team, id, &c)
	return c, name, ok && c.Host != "" && c.From != "", err
}

// SaveMail grava o remetente de e-mail padrão (cria o primeiro, se não houver nenhum).
func SaveMail(ctx context.Context, st *store.Store, box *secrets.Box, c EmailConfig) error {
	c.To = nil
	return saveDefault(ctx, st, box, SenderMail, c)
}

// LoadBot lê o bot do Telegram padrão (ok=false: não configurado).
func LoadBot(ctx context.Context, st *store.Store, box *secrets.Box) (TelegramBot, bool, error) {
	b, _, ok, err := LoadBotID(ctx, st, box, 0)
	return b, ok, err
}

// LoadBotID lê um bot pelo id, de qualquer equipe (0 = o padrão do sistema), como LoadMailID.
func LoadBotID(ctx context.Context, st *store.Store, box *secrets.Box, id int64) (TelegramBot, string, bool, error) {
	return LoadBotIn(ctx, st, box, anyTeam, id)
}

// LoadBotIn é o LoadBotID de quem é de uma equipe (0.0.90).
func LoadBotIn(ctx context.Context, st *store.Store, box *secrets.Box, team, id int64) (TelegramBot, string, bool, error) {
	var b TelegramBot
	name, ok, err := loadSender(ctx, st, box, SenderTelegram, team, id, &b)
	return b, name, ok && b.Token != "", err
}

// SaveBot grava o bot padrão (cria o primeiro, se não houver nenhum).
func SaveBot(ctx context.Context, st *store.Store, box *secrets.Box, b TelegramBot) error {
	return saveDefault(ctx, st, box, SenderTelegram, b)
}

func saveDefault(ctx context.Context, st *store.Store, box *secrets.Box, kind string, v any) error {
	raw, _ := json.Marshal(v)
	sealed, err := box.Seal(string(raw))
	if err != nil {
		return err
	}
	switch x, err := st.DefaultSender(ctx, kind); {
	case errors.Is(err, store.ErrNotFound):
		if _, err := st.CreateSender(ctx, kind, DefaultName(kind), sealed); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if err := st.UpdateSender(ctx, x.ID, x.Name, sealed); err != nil {
			return err
		}
	}
	return MirrorDefault(ctx, st, kind)
}

// SaveSender cria (id 0) ou altera um remetente e mantém o espelho do padrão. Devolve o id.
func SaveSender(ctx context.Context, st *store.Store, box *secrets.Box, kind string, id int64, name string, v any) (int64, error) {
	return SaveSenderIn(ctx, st, box, 0, kind, id, name, v)
}

// SaveSenderIn é o SaveSender de uma equipe (0.0.90; team vale só na criação: o remetente não muda de equipe).
func SaveSenderIn(ctx context.Context, st *store.Store, box *secrets.Box, team int64, kind string, id int64, name string, v any) (int64, error) {
	raw, _ := json.Marshal(v)
	sealed, err := box.Seal(string(raw))
	if err != nil {
		return 0, err
	}
	if id == 0 {
		if id, err = st.CreateSenderIn(ctx, team, kind, name, sealed); err != nil {
			return 0, err
		}
	} else if err := st.UpdateSender(ctx, id, name, sealed); err != nil {
		return 0, err
	}
	return id, MirrorDefault(ctx, st, kind)
}

// MirrorDefault copia o padrão do tipo para settings, no formato até a 0.0.82 (sem nenhum, apaga): quem voltar para uma
// versão anterior continua com o SMTP e o bot funcionando.
func MirrorDefault(ctx context.Context, st *store.Store, kind string) error {
	x, err := st.DefaultSender(ctx, kind)
	if errors.Is(err, store.ErrNotFound) {
		return st.DeleteSetting(ctx, keyOf(kind))
	}
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, keyOf(kind), x.Config)
}

// EnsureSenders roda na subida do Server (0.0.83): o SMTP e o bot de antes (em settings) viram os remetentes padrão.
// Se uma versão anterior mudou o SMTP ou o bot depois disso (uma volta e um novo avanço de versão), o padrão é
// atualizado a partir de settings. Devolve quantos remetentes criou ou atualizou.
func EnsureSenders(ctx context.Context, st *store.Store, box *secrets.Box) (int, error) {
	n := 0
	for _, kind := range []string{SenderMail, SenderTelegram} {
		m, err := st.GetSettings(ctx, keyOf(kind))
		if err != nil {
			return n, err
		}
		legacy := m[keyOf(kind)]
		x, err := st.DefaultSender(ctx, kind)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if legacy == "" {
				continue
			}
			if _, err := st.CreateSender(ctx, kind, DefaultName(kind), legacy); err != nil {
				return n, err
			}
			n++
		case err != nil:
			return n, err
		case legacy == "":
			if err := MirrorDefault(ctx, st, kind); err != nil {
				return n, err
			}
		case legacy != x.Config:
			a, errA := box.Open(legacy)
			b, errB := box.Open(x.Config)
			if errA == nil && (errB != nil || a != b) {
				if err := st.UpdateSender(ctx, x.ID, x.Name, legacy); err != nil {
					return n, err
				}
				n++
			}
		}
	}
	return n, nil
}

// MailReady diz se o sistema consegue mandar e-mail (o 2FA por e-mail só aparece assim).
func MailReady(ctx context.Context, st *store.Store, box *secrets.Box) bool {
	_, ok, err := LoadMail(ctx, st, box)
	return ok && err == nil
}

// ------------------------------------------------------------------ validação

var hostRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$|^\[?[0-9a-fA-F:.]+\]?$`)

// CheckAddress confere um endereço de e-mail simples (sem nome, sem vírgulas).
func CheckAddress(a string) (string, error) {
	a = strings.TrimSpace(a)
	p, err := mail.ParseAddress(a)
	if err != nil || p.Address != a || len(a) > 254 || strings.ContainsAny(a, "\r\n,;<>") {
		return "", fmt.Errorf("e-mail inválido: %q", a)
	}
	return a, nil
}

// NormalizeMail confere a configuração do remetente de e-mail. A senha é conferida por quem chama (pode ser a gravada).
func NormalizeMail(c EmailConfig) (EmailConfig, error) {
	c.Host = strings.TrimSpace(c.Host)
	c.User = strings.TrimSpace(c.User)
	c.FromName = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(c.FromName))
	if c.Host == "" || !hostRE.MatchString(c.Host) {
		return c, errors.New("informe o servidor SMTP (nome ou IP)")
	}
	switch c.Security {
	case "none", "starttls", "ssl":
	default:
		return c, errors.New("escolha a segurança da conexão")
	}
	if c.Port == 0 {
		c.Port = map[string]int{"none": 25, "starttls": 587, "ssl": 465}[c.Security]
	}
	if c.Port < 1 || c.Port > 65535 {
		return c, errors.New("porta inválida")
	}
	switch c.Auth {
	case "none":
		c.User, c.Password = "", ""
	case "login":
		if c.User == "" {
			return c, errors.New("informe o usuário do SMTP (ou escolha sem autenticação)")
		}
	default:
		return c, errors.New("escolha o tipo de autenticação")
	}
	var err error
	if c.From, err = CheckAddress(c.From); err != nil {
		return c, errors.New("remetente: " + err.Error())
	}
	if c.ReplyTo = strings.TrimSpace(c.ReplyTo); c.ReplyTo != "" {
		if c.ReplyTo, err = CheckAddress(c.ReplyTo); err != nil {
			return c, errors.New("responder para: " + err.Error())
		}
	}
	if len([]rune(c.FromName)) > 100 {
		return c, errors.New("nome do remetente muito longo")
	}
	c.To = nil
	return c, nil
}

var chatRE = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)

// NormalizeBot confere o token do bot (pode vir vazio para manter o gravado). Os destinatários ficam em Destinatários.
func NormalizeBot(b TelegramBot) (TelegramBot, error) {
	b.Token = strings.TrimSpace(b.Token)
	if b.Token != "" && !tokenRE.MatchString(b.Token) {
		return b, errors.New("token inválido: copie o token completo que o @BotFather mostrou (número:letras)")
	}
	b.Recipients = nil
	return b, nil
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ------------------------------------------------------------------ canais antigos

// ConvertLegacyChannels passa os canais criados antes do remetente central (cada um com o seu SMTP ou token) para o
// modelo novo: o primeiro SMTP vira o remetente (se ainda não houver), o primeiro token vira o bot com os chats como
// destinatários; cada canal fica só com os endereços ou os destinatários. Um canal com SMTP ou token diferente do
// central mantém o próprio (e continua funcionando).
func ConvertLegacyChannels(ctx context.Context, st *store.Store, box *secrets.Box) (int, error) {
	chans, err := st.ListChannels(ctx)
	if err != nil {
		return 0, err
	}
	sender, hasSender, err := LoadMail(ctx, st, box)
	if err != nil {
		return 0, err
	}
	bot, hasBot, err := LoadBot(ctx, st, box)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ch := range chans {
		plain, err := box.Open(ch.Config)
		if err != nil {
			continue
		}
		var out any
		switch ch.Type {
		case "email":
			var c EmailConfig
			if json.Unmarshal([]byte(plain), &c) != nil || c.Host == "" {
				continue // já no formato novo
			}
			if !hasSender {
				sender, hasSender = c, true
				if sender.Auth == "" {
					sender.Auth = map[bool]string{true: "login", false: "none"}[c.User != ""]
				}
				if err := SaveMail(ctx, st, box, sender); err != nil {
					return n, err
				}
			}
			if !sameSMTP(sender, c) {
				continue // outro servidor: o canal segue com o dele
			}
			out = EmailList{To: c.To}
		case "telegram":
			var c TelegramConfig
			if json.Unmarshal([]byte(plain), &c) != nil || c.Token == "" {
				continue
			}
			if !hasBot {
				bot, hasBot = TelegramBot{Token: c.Token}, true
			}
			if bot.Token != c.Token {
				continue
			}
			var ids []string
			for _, chat := range c.ChatIDs {
				id := ""
				for _, r := range bot.Recipients {
					if r.ChatID == chat {
						id = r.ID
					}
				}
				if id == "" {
					id = newID()
					bot.Recipients = append(bot.Recipients, TgRecipient{ID: id, Name: ch.Name + " · " + chat, ChatID: chat})
				}
				ids = append(ids, id)
			}
			if err := SaveBot(ctx, st, box, bot); err != nil {
				return n, err
			}
			out = TelegramList{Recipients: ids}
		default:
			continue
		}
		raw, _ := json.Marshal(out)
		sealed, err := box.Seal(string(raw))
		if err != nil {
			return n, err
		}
		if err := st.UpdateChannel(ctx, ch.ID, ch.Name, sealed, ch.Enabled); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func sameSMTP(a, b EmailConfig) bool {
	return strings.EqualFold(a.Host, b.Host) && a.Port == b.Port && a.User == b.User && a.Password == b.Password && strings.EqualFold(a.From, b.From)
}

// ------------------------------------------------------------------ envio

// mailFor devolve o servidor e os destinatários de um canal de e-mail (o remetente central, ou o próprio do canal antigo).
func (s *Service) mailFor(ctx context.Context, plain string) (EmailConfig, []string, error) {
	var legacy EmailConfig
	if json.Unmarshal([]byte(plain), &legacy) == nil && legacy.Host != "" {
		return legacy, legacy.To, nil
	}
	var list EmailList
	if err := json.Unmarshal([]byte(plain), &list); err != nil {
		return EmailConfig{}, nil, err
	}
	cfg, ok, err := LoadMail(ctx, s.Store, s.Box)
	if err != nil {
		return cfg, nil, err
	}
	if !ok {
		return cfg, nil, errors.New("o remetente de e-mail não está configurado (Notificações › Remetentes)")
	}
	return cfg, list.To, nil
}

// telegramFor devolve o token e os chats de um canal do Telegram.
func (s *Service) telegramFor(ctx context.Context, plain string) (TelegramConfig, error) {
	var legacy TelegramConfig
	if json.Unmarshal([]byte(plain), &legacy) == nil && legacy.Token != "" {
		return legacy, nil
	}
	var list TelegramList
	if err := json.Unmarshal([]byte(plain), &list); err != nil {
		return TelegramConfig{}, err
	}
	bot, ok, err := LoadBot(ctx, s.Store, s.Box)
	if err != nil {
		return TelegramConfig{}, err
	}
	if !ok {
		return TelegramConfig{}, errors.New("o bot do Telegram não está configurado (Notificações › Remetentes)")
	}
	cfg := TelegramConfig{Token: bot.Token}
	for _, id := range list.Recipients {
		if r, ok := bot.Recipient(id); ok {
			cfg.ChatIDs = append(cfg.ChatIDs, r.ChatID)
		}
	}
	if len(cfg.ChatIDs) == 0 {
		return cfg, errors.New("nenhum destinatário do Telegram neste canal (os escolhidos podem ter sido removidos do bot)")
	}
	return cfg, nil
}

// SendMailSimple manda um e-mail curto (teste do remetente, código do 2FA) pelo remetente central.
func (s *Service) SendMailSimple(ctx context.Context, cfg EmailConfig, to, subject, text, html string) error {
	raw, err := BuildMessage(cfg, []string{to}, subject, text, html, nil, nil, s.now())
	if err != nil {
		return err
	}
	return SendMail(ctx, cfg, []string{to}, raw)
}
