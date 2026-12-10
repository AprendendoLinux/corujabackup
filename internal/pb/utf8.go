package pb

import (
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// FixUTF8 troca, em todos os campos de texto da mensagem (inclusive dentro de listas, mapas e mensagens aninhadas), os
// bytes que não são UTF-8 válido por "�". O protobuf recusa texto inválido: sem isso, um nome de arquivo gravado em
// Latin-1 (ex.: "Atualiza\xe7\xe3o.jpg") no andamento ou no log derrubava o canal inteiro com o Server.
// Devolve true se mudou alguma coisa.
func FixUTF8(m proto.Message) bool {
	if m == nil {
		return false
	}
	return fixMsg(m.ProtoReflect())
}

func fixMsg(m protoreflect.Message) bool {
	if !m.IsValid() {
		return false
	}
	changed := false
	var later []func() // alterações feitas depois da varredura (mudar a mensagem durante o Range não é garantido)
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList():
			l := v.List()
			for i := 0; i < l.Len(); i++ {
				switch fd.Kind() {
				case protoreflect.StringKind:
					if s := l.Get(i).String(); !utf8.ValidString(s) {
						l.Set(i, protoreflect.ValueOfString(clean(s)))
						changed = true
					}
				case protoreflect.MessageKind, protoreflect.GroupKind:
					if fixMsg(l.Get(i).Message()) {
						changed = true
					}
				}
			}
		case fd.IsMap():
			mp := v.Map()
			strVal := fd.MapValue().Kind() == protoreflect.StringKind
			msgVal := fd.MapValue().Kind() == protoreflect.MessageKind
			strKey := fd.MapKey().Kind() == protoreflect.StringKind
			mp.Range(func(k protoreflect.MapKey, mv protoreflect.Value) bool {
				if msgVal && fixMsg(mv.Message()) {
					changed = true
				}
				badKey := strKey && !utf8.ValidString(k.String())
				badVal := strVal && !utf8.ValidString(mv.String())
				if badKey || badVal {
					changed = true
					k, mv := k, mv
					later = append(later, func() {
						nv := mv
						if badVal {
							nv = protoreflect.ValueOfString(clean(mv.String()))
						}
						nk := k
						if badKey {
							mp.Clear(k)
							nk = protoreflect.ValueOfString(clean(k.String())).MapKey()
						}
						mp.Set(nk, nv)
					})
				}
				return true
			})
		case fd.Kind() == protoreflect.StringKind:
			if s := v.String(); !utf8.ValidString(s) {
				changed = true
				fd := fd
				later = append(later, func() { m.Set(fd, protoreflect.ValueOfString(clean(s))) })
			}
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			if fixMsg(v.Message()) {
				changed = true
			}
		}
		return true
	})
	for _, f := range later {
		f()
	}
	return changed
}

func clean(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
