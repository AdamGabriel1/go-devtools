package dotlink

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func preparar(t *testing.T) (repo, home string) {
	t.Helper()
	tmp := t.TempDir()
	repo = filepath.Join(tmp, "dotfiles")
	os.MkdirAll(filepath.Join(repo, "cfg"), 0o755)
	os.WriteFile(filepath.Join(repo, "bashrc"), []byte("x"), 0o644)
	home = filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	return repo, home
}

func TestLerManifesto(t *testing.T) {
	entrada := "# comentário\nnvim  ~/.config/nvim   # config\n\nbashrc ~/.bashrc\n"
	regras, err := Ler(strings.NewReader(entrada), "/home/ana")
	if err != nil {
		t.Fatal(err)
	}
	if len(regras) != 2 || regras[0].Destino != "/home/ana/.config/nvim" || regras[1].Destino != "/home/ana/.bashrc" {
		t.Fatalf("regras erradas: %+v", regras)
	}
}

func TestManifestoInvalido(t *testing.T) {
	casos := map[string]string{
		"coluna única":        "so_uma_coluna\n",
		"destino relativo":    "x relativo/caminho\n",
		"origem fora do repo": "../../etc/passwd ~/x\n",
		"origem absoluta":     "/etc/passwd ~/x\n",
	}
	for nome, c := range casos {
		if _, err := Ler(strings.NewReader(c), "/h"); err == nil {
			t.Errorf("%s: esperava erro", nome)
		}
	}
}

func TestPlanoAplicarEIdempotencia(t *testing.T) {
	repo, home := preparar(t)
	regras := []Regra{
		{Origem: "bashrc", Destino: filepath.Join(home, ".bashrc")},
		{Origem: "cfg", Destino: filepath.Join(home, ".config/cfg")},
		{Origem: "faltando", Destino: filepath.Join(home, ".x")},
	}
	acoes := Planejar(repo, regras)
	if acoes[0].Estado != Criar || acoes[2].Estado != OrigemAusente {
		t.Fatalf("plano inesperado: %+v", acoes)
	}
	for _, r := range Aplicar(repo, acoes, Opcoes{}) {
		if r.Erro != nil {
			t.Fatal(r.Erro)
		}
	}
	if target, _ := os.Readlink(filepath.Join(home, ".bashrc")); target != filepath.Join(repo, "bashrc") {
		t.Fatalf("link errado: %s", target)
	}
	if acoes := Planejar(repo, regras); acoes[0].Estado != Ok {
		t.Fatalf("esperava ok, veio %s", acoes[0].Estado)
	}
}

func TestConflitoSemBackupNaoAltera(t *testing.T) {
	repo, home := preparar(t)
	destino := filepath.Join(home, ".bashrc")
	os.WriteFile(destino, []byte("meu arquivo"), 0o644)

	acoes := Planejar(repo, []Regra{{Origem: "bashrc", Destino: destino}})
	if acoes[0].Estado != Conflito {
		t.Fatalf("esperava conflito, veio %s", acoes[0].Estado)
	}
	Aplicar(repo, acoes, Opcoes{})
	if data, _ := os.ReadFile(destino); string(data) != "meu arquivo" {
		t.Fatal("arquivo real foi alterado sem --backup")
	}
}

func TestConflitoComBackupMoveOArquivo(t *testing.T) {
	repo, home := preparar(t)
	destino := filepath.Join(home, ".bashrc")
	os.WriteFile(destino, []byte("meu arquivo"), 0o644)
	backup := filepath.Join(home, ".dotlink-backup")

	res := Aplicar(repo, Planejar(repo, []Regra{{Origem: "bashrc", Destino: destino}}), Opcoes{Backup: backup})
	if len(res) != 1 || res[0].Erro != nil || res[0].Backup == "" {
		t.Fatalf("resultado inesperado: %+v", res)
	}
	if data, _ := os.ReadFile(res[0].Backup); string(data) != "meu arquivo" {
		t.Fatal("backup não preservou o conteúdo")
	}
	if target, _ := os.Readlink(destino); target != filepath.Join(repo, "bashrc") {
		t.Fatalf("link não foi criado após backup: %s", target)
	}
}

func TestDesfazerRemoveSoOsNossosLinks(t *testing.T) {
	repo, home := preparar(t)
	regras := []Regra{{Origem: "bashrc", Destino: filepath.Join(home, ".bashrc")}}
	Aplicar(repo, Planejar(repo, regras), Opcoes{})

	// Um link alheio ao repositório não deve ser tocado.
	alheio := filepath.Join(home, ".alheio")
	os.Symlink("/outro/lugar", alheio)

	removidos, err := Desfazer(repo, append(regras, Regra{Origem: "bashrc", Destino: alheio}))
	if err != nil || len(removidos) != 1 {
		t.Fatalf("desfazer: %v, removidos %d", err, len(removidos))
	}
	if _, err := os.Lstat(alheio); err != nil {
		t.Fatal("link alheio foi removido")
	}
}

func TestInicializarGeraManifesto(t *testing.T) {
	repo, home := preparar(t)
	os.WriteFile(filepath.Join(repo, ".zshrc"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("x"), 0o644)

	caminho, err := Inicializar(repo, home)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(caminho)
	s := string(data)
	if !strings.Contains(s, "bashrc") || !strings.Contains(s, "~/.bashrc") || !strings.Contains(s, "~/.zshrc") {
		t.Fatalf("manifesto inesperado:\n%s", s)
	}
	if strings.Contains(s, "README") {
		t.Fatal("README não deveria entrar no manifesto")
	}
	if _, err := Inicializar(repo, home); err == nil {
		t.Fatal("não deve sobrescrever manifesto existente")
	}
}
