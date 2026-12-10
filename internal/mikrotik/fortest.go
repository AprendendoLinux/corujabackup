package mikrotik

import "context"

// RunForTest e OutputForTest executam um comando no roteador (só para testes de integração de outros pacotes).
func RunForTest(ctx context.Context, c Config, cmd string) error {
	_, err := OutputForTest(ctx, c, cmd)
	return err
}

func OutputForTest(ctx context.Context, c Config, cmd string) (string, error) {
	r, err := Dial(ctx, c)
	if err != nil {
		return "", err
	}
	defer r.Close()
	return r.run(cmd)
}
