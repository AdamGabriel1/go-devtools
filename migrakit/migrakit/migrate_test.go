package migrakit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func escrever(t *testing.T, dir, nome, conteudo string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, nome), []byte(conteudo), 0o644); err != nil {
		t.Fatal(err)
	}
}

func projeto(t *testing.T) (dir string, banco *Banco) {
	t.Helper()
	dir = t.TempDir()
	escrever(t, dir, "0001_usuarios.sql", "-- +up\nCREATE TABLE usuarios (id INTEGER PRIMARY KEY);\n-- +down\nDROP TABLE usuarios;\n")
	escrever(t, dir, "0002_pedidos.sql", "-- +up\nCREATE TABLE pedidos (id INTEGER PRIMARY KEY);\n-- +down\nDROP TABLE pedidos;\n")
	b, err := Abrir(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Fechar() })
	return dir, b
}

func TestUpAplicaTudoEStatus(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	feitas, err := b.Up(migs, 0)
	if err != nil || len(feitas) != 2 {
		t.Fatalf("up: %d feitas, erro %v", len(feitas), err)
	}
	sit, _ := b.Situacoes(migs)
	for _, s := range sit {
		if s.Estado != Aplicada {
			t.Fatalf("%s deveria estar aplicada, veio %s", s.Migracao.Arquivo, s.Estado)
		}
	}
	if feitas, _ := b.Up(migs, 0); len(feitas) != 0 {
		t.Fatal("segunda rodada não deveria aplicar nada")
	}
}

func TestUpComLimite(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	feitas, _ := b.Up(migs, 1)
	if len(feitas) != 1 || feitas[0].Versao != 1 {
		t.Fatalf("up -n 1 aplicou %+v", feitas)
	}
}

func TestDownDesfazN(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	b.Up(migs, 0)
	revertidas, err := b.Down(migs, 2)
	if err != nil || len(revertidas) != 2 || revertidas[0].Versao != 2 {
		t.Fatalf("down -n 2: %+v, %v", revertidas, err)
	}
	sit, _ := b.Situacoes(migs)
	for _, s := range sit {
		if s.Estado != Pendente {
			t.Fatalf("depois do down tudo deveria estar pendente, %s está %s", s.Migracao.Arquivo, s.Estado)
		}
	}
}

func TestDetectaMigracaoAlterada(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	b.Up(migs, 0)

	escrever(t, dir, "0001_usuarios.sql", "-- +up\nCREATE TABLE outra (x INT);\n-- +down\nDROP TABLE outra;\n")
	migs, _ = Carregar(dir)
	if _, err := b.Up(migs, 0); err == nil || !strings.Contains(err.Error(), "alterada") {
		t.Fatalf("up deveria recusar migração alterada, erro: %v", err)
	}
	if _, err := b.Down(migs, 1); err == nil {
		t.Fatal("down também deveria recusar migração alterada")
	}
}

func TestDetectaArquivoAusente(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	b.Up(migs, 0)
	os.Remove(filepath.Join(dir, "0002_pedidos.sql"))
	migs, _ = Carregar(dir)
	if err := b.Verificar(migs); err == nil || !strings.Contains(err.Error(), "sumiu") {
		t.Fatalf("esperava erro de arquivo ausente, veio %v", err)
	}
}

func TestFalhaRevertTransacao(t *testing.T) {
	dir := t.TempDir()
	escrever(t, dir, "0001_ruim.sql", "-- +up\nCREATE TABLE a (x INT);\nISTO NAO E SQL;\n-- +down\n")
	b, _ := Abrir(filepath.Join(t.TempDir(), "x.db"))
	defer b.Fechar()
	migs, _ := Carregar(dir)
	if _, err := b.Up(migs, 0); err == nil {
		t.Fatal("esperava erro de SQL")
	}
	sit, _ := b.Situacoes(migs)
	if sit[0].Estado != Pendente {
		t.Fatalf("falha deveria deixar a migração pendente, veio %s", sit[0].Estado)
	}
	// A tabela criada antes do erro também não pode existir: a transação foi revertida.
	if _, err := b.db.Exec("SELECT * FROM a"); err == nil {
		t.Fatal("tabela criada antes do erro não foi revertida")
	}
}

func TestPlanejarNaoAltera(t *testing.T) {
	dir, b := projeto(t)
	migs, _ := Carregar(dir)
	plano, err := b.Planejar(migs, "up", 0)
	if err != nil || len(plano) != 2 {
		t.Fatalf("plano: %d, %v", len(plano), err)
	}
	if sit, _ := b.Situacoes(migs); sit[0].Estado != Pendente {
		t.Fatal("planejar não deveria aplicar nada")
	}
}

func TestVersaoDuplicadaRecusada(t *testing.T) {
	dir := t.TempDir()
	escrever(t, dir, "0001_a.sql", "-- +up\nSELECT 1;\n-- +down\n")
	escrever(t, dir, "0001_b.sql", "-- +up\nSELECT 1;\n-- +down\n")
	if _, err := Carregar(dir); err == nil {
		t.Fatal("versão duplicada deveria ser recusada")
	}
}

func TestSepararSecoes(t *testing.T) {
	if _, _, err := separar("sem marcas"); err == nil {
		t.Fatal("sem marcas deveria dar erro")
	}
	if _, _, err := separar("-- +down\nx\n-- +up\ny"); err == nil {
		t.Fatal("ordem invertida deveria dar erro")
	}
	up, down, err := separar("-- +up\nCREATE TABLE t(x);\n-- +down\nDROP TABLE t;")
	if err != nil || up != "CREATE TABLE t(x);" || down != "DROP TABLE t;" {
		t.Fatalf("separar: %q %q %v", up, down, err)
	}
}

func TestNovaCriaProximaVersao(t *testing.T) {
	dir := t.TempDir()
	escrever(t, dir, "0007_x.sql", "-- +up\nSELECT 1;\n-- +down\n")
	arq, err := Nova(dir, "novidade")
	if err != nil || filepath.Base(arq) != "0008_novidade.sql" {
		t.Fatalf("nova: %s, %v", arq, err)
	}
	if _, err := Nova(dir, "Nome Ruim"); err == nil {
		t.Fatal("nome inválido deveria ser recusado")
	}
}
