package report

import (
	_ "embed"

	"golang.org/x/image/font/gofont/gomono"
)

// Fontes dos PDFs e dos gráficos: Inter (SIL OFL 1.1, assets/fonts/OFL.txt) para o texto e Go Mono para o log. São
// embutidas em UTF-8 (acentos corretos, sem a conversão para cp1252 das fontes padrão do PDF).
var (
	//go:embed assets/fonts/Inter-Regular.ttf
	interRegular []byte
	//go:embed assets/fonts/Inter-SemiBold.ttf
	interSemiBold []byte
	//go:embed assets/fonts/Inter-Bold.ttf
	interBold []byte
	monoTTF   = gomono.TTF
)
