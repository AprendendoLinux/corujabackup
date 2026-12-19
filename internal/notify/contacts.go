package notify

// Destinatários (0.0.52): cada destinatário é uma pessoa, equipe ou grupo com um nome e, juntos, os e-mails e os IDs do
// Telegram dele. O remetente (SMTP e bot) é um só, em Remetentes; o bot deixou de guardar destinatários.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
)

// TypeContact é o tipo de canal do destinatário único (e-mail e/ou Telegram).
const TypeContact = "contact"

// Contact é para onde vai um destinatário: e-mails e/ou IDs de chat do Telegram.
type Contact struct {
	Emails   []string `json:"emails"`
	Telegram []string `json:"telegram"`
	// MailSender e TgSender: o remetente de e-mail e o bot que mandam para este destinatário (0 = o padrão; 0.0.83)
	MailSender int64 `json:"mail_sender,omitempty"`
	TgSender   int64 `json:"tg_sender,omitempty"`
}

// CheckChatID confere um ID de chat do Telegram (usuário, grupo ou @canal).
func CheckChatID(c string) (string, error) {
	c = strings.TrimSpace(c)
	if !chatRE.MatchString(c) {
		return "", fmt.Errorf("ID do Telegram inválido: %q (use o número do usuário ou grupo, ex.: 123456789 ou -1001234567890, ou o @ de um canal)", c)
	}
	return c, nil
}

// NormalizeContact confere e tira repetições; precisa de pelo menos um e-mail ou um ID do Telegram.
func NormalizeContact(c Contact) (Contact, error) {
	out := Contact{Emails: []string{}, Telegram: []string{}, MailSender: max(c.MailSender, 0), TgSender: max(c.TgSender, 0)}
	seen := map[string]bool{}
	for _, e := range c.Emails {
		if strings.TrimSpace(e) == "" {
			continue
		}
		a, err := CheckAddress(e)
		if err != nil {
			return out, err
		}
		if k := strings.ToLower(a); !seen[k] {
			seen[k] = true
			out.Emails = append(out.Emails, a)
		}
	}
	for _, t := range c.Telegram {
		if strings.TrimSpace(t) == "" {
			continue
		}
		id, err := CheckChatID(t)
		if err != nil {
			return out, err
		}
		if !seen["tg:"+id] {
			seen["tg:"+id] = true
			out.Telegram = append(out.Telegram, id)
		}
	}
	switch {
	case len(out.Emails) == 0 && len(out.Telegram) == 0:
		return out, errors.New("informe pelo menos um e-mail ou um ID do Telegram")
	case len(out.Emails) > 50:
		return out, errors.New("no máximo 50 e-mails por destinatário")
	case len(out.Telegram) > 20:
		return out, errors.New("no máximo 20 IDs do Telegram por destinatário")
	}
	return out, nil
}

// ConvertToContacts passa as listas de e-mail e de Telegram (que usam os remetentes centrais) para destinatários e
// transforma cada destinatário que estava no bot num destinatário próprio (se ninguém já tiver o mesmo ID). Os canais
// antigos, com SMTP ou token próprios, ficam como estão. Pode rodar várias vezes: o que já foi convertido não muda.
func ConvertToContacts(ctx context.Context, st *store.Store, box *secrets.Box) (int, error) {
	chans, err := st.ListChannels(ctx)
	if err != nil {
		return 0, err
	}
	bot, _, err := LoadBot(ctx, st, box)
	if err != nil {
		return 0, err
	}
	n := 0
	covered := map[string]bool{} // IDs do Telegram que já estão em algum destinatário
	seal := func(c Contact) (string, error) {
		raw, _ := json.Marshal(c)
		return box.Seal(string(raw))
	}
	for _, ch := range chans {
		plain, err := box.Open(ch.Config)
		if err != nil {
			continue
		}
		var c Contact
		switch ch.Type {
		case TypeContact:
			if json.Unmarshal([]byte(plain), &c) == nil {
				for _, t := range c.Telegram {
					covered[t] = true
				}
			}
			continue
		case "email":
			var legacy EmailConfig
			if json.Unmarshal([]byte(plain), &legacy) != nil || legacy.Host != "" {
				continue // servidor próprio: continua como está
			}
			c = Contact{Emails: legacy.To, Telegram: []string{}}
		case "telegram":
			var legacy TelegramConfig
			if json.Unmarshal([]byte(plain), &legacy) == nil && legacy.Token != "" {
				continue // bot próprio
			}
			var list TelegramList
			if json.Unmarshal([]byte(plain), &list) != nil {
				continue
			}
			c = Contact{Emails: []string{}, Telegram: []string{}}
			for _, id := range list.Recipients {
				if r, ok := bot.Recipient(id); ok {
					c.Telegram = append(c.Telegram, r.ChatID)
					covered[r.ChatID] = true
				}
			}
		default:
			continue
		}
		sealed, err := seal(c)
		if err != nil {
			return n, err
		}
		if err := st.SetChannelKind(ctx, ch.ID, TypeContact, sealed); err != nil {
			return n, err
		}
		n++
	}
	if len(bot.Recipients) == 0 {
		return n, nil
	}
	for _, r := range bot.Recipients {
		if covered[r.ChatID] {
			continue
		}
		sealed, err := seal(Contact{Emails: []string{}, Telegram: []string{r.ChatID}})
		if err != nil {
			return n, err
		}
		for i := 1; ; i++ {
			name := r.Name
			if i > 1 {
				name = fmt.Sprintf("%s (Telegram %d)", r.Name, i)
			}
			_, err := st.CreateChannel(ctx, name, TypeContact, sealed, true)
			if errors.Is(err, store.ErrDuplicate) && i < 50 {
				continue
			}
			if err != nil {
				return n, err
			}
			break
		}
		covered[r.ChatID] = true
		n++
	}
	if len(bot.Recipients) == 0 { // nada a tirar do bot (e sem bot nenhum não se cria um vazio)
		return n, nil
	}
	bot.Recipients = nil
	return n, SaveBot(ctx, st, box, bot)
}
