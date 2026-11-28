package report

import _ "embed"

// DefaultLogo é a coruja padrão de e-mails e PDFs (160 px, fundo transparente), usada quando não há logo próprio nem do tema.
//
//go:embed assets/logo-coruja.png
var DefaultLogo []byte
