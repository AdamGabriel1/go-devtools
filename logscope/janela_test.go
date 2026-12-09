package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const logExemplo = `2026-01-01 INFO iniciando
2026-01-01 INFO conectando
2026-01-01 ERROR timeout na API
2026-01-01 INFO tentando de novo
2026-01-01 INFO recebido
2026-01-01 WARN disco 90%
`

func rodar(t *testing.T, args []string, entrada string) string {
	t.Helper()
	var out bytes.Buffer
	if err := executar(args, &out, strings.NewReader(entrada)); err != nil {
		t.Fatalf("executar(%v): %v", args, err)
	}
	return out.String()
}

func TestNivel(t *testing.T) {
	casos := map[string]string{
		"2026-01-01 ERROR falhou": "ERROR",
		"[warning] disco cheio":   "WARN",
		"info: iniciado":          "INFO",
		"sem nível nenhum":        "",
		"debug_mode=true sem tag": "",
	}
	for linha, esperado := range casos {
		if got := Nivel(linha); got != esperado {
			t.Errorf("Nivel(%q) = %q, esperado %q", linha, got, esperado)
		}
	}
}

func TestFiltroPorNivelMinimo(t *testing.T) {
	f, _ := NovoFiltro("WARN", "")
	if !f.Aceita("ERROR x") || !f.Aceita("WARN y") || f.Aceita("INFO z") {
		t.Fatal("nível mínimo WARN deveria aceitar WARN e acima")
	}
	if f.Aceita("linha sem nível") {
		t.Fatal("linha sem nível não deveria passar com filtro de nível")
	}
}

func TestOpcoesInvalidas(t *testing.T) {
	if _, err := NovoFiltro("GRAVE", ""); err == nil {
		t.Fatal("nível inválido deveria dar erro")
	}
	if _, err := NovoFiltro("", "("); err == nil {
		t.Fatal("regex inválida deveria dar erro")
	}
}

func TestContextoAntesEDepois(t *testing.T) {
	saida := rodar(t, []string{"-nivel", "ERROR", "-C", "1"}, logExemplo)
	linhas := strings.Split(strings.TrimSpace(saida), "\n")
	// Espera: linha 2 (contexto), 3 (ERROR), 4 (contexto).
	if len(linhas) != 3 || !strings.Contains(linhas[1], "timeout") || !strings.Contains(linhas[0], "conectando") {
		t.Fatalf("contexto errado:\n%s", saida)
	}
}

func TestInverter(t *testing.T) {
	saida := rodar(t, []string{"-v", "-grep", "INFO"}, logExemplo)
	if strings.Contains(saida, "INFO") || !strings.Contains(saida, "WARN disco") {
		t.Fatalf("inversão errada:\n%s", saida)
	}
}

func TestResumo(t *testing.T) {
	saida := rodar(t, []string{"-resumo"}, logExemplo)
	if !strings.Contains(saida, "linhas: 6") || !strings.Contains(saida, "INFO") || !strings.Contains(saida, "ERROR") {
		t.Fatalf("resumo errado:\n%s", saida)
	}
}

func TestJSON(t *testing.T) {
	saida := rodar(t, []string{"-json", "-nivel", "WARN"}, logExemplo)
	var reg registroJSON
	if err := json.Unmarshal([]byte(strings.Split(saida, "\n")[0]), &reg); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, saida)
	}
	if reg.Nivel != "ERROR" || reg.Linha != 3 {
		t.Fatalf("registro: %+v", reg)
	}
}

func TestVariosArquivosPrefixamNome(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.log")
	b := filepath.Join(dir, "b.log")
	os.WriteFile(a, []byte("ERROR em a\n"), 0o644)
	os.WriteFile(b, []byte("ERROR em b\n"), 0o644)
	saida := rodar(t, []string{"-sem-cor", "-nivel", "ERROR", a, b}, "")
	if !strings.Contains(saida, "a.log:ERROR em a") || !strings.Contains(saida, "b.log:ERROR em b") {
		t.Fatalf("prefixos errados:\n%s", saida)
	}
}

func TestSemCorNaoTemEscapeAnsi(t *testing.T) {
	saida := rodar(t, []string{"-sem-cor", "-nivel", "ERROR"}, logExemplo)
	if strings.Contains(saida, "\033[") {
		t.Fatal("saída tem códigos ANSI com -sem-cor")
	}
}
