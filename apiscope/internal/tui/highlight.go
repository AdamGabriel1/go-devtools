package tui

import (
	"bytes"
	"encoding/json"
	"strings"
)

// HighlightJSON devolve o JSON formatado e com destaque de sintaxe básico.
// Em caso de JSON inválido, devolve o texto bruto sem cores — nunca pânico.
func HighlightJSON(data []byte) string {
	var indented bytes.Buffer
	if err := json.Indent(&indented, data, "", "  "); err != nil {
		return string(data)
	}
	return highlight(string(indented.Bytes()))
}

// highlight percorre o JSON caractere a caractere e aplica cores por token:
// chaves, strings, números e literais (true/false/null).
func highlight(s string) string {
	var b strings.Builder
	i := 0
	n := len(s)
	for i < n {
		c := s[i]
		switch {
		case c == '"':
			j := i + 1
			closed := false
			for j < n {
				if s[j] == '\\' {
					j += 2
					continue
				}
				if s[j] == '"' {
					j++
					closed = true
					break
				}
				j++
			}
			if !closed || j > n {
				// String não fechada: renderiza o resto bruto.
				b.WriteString(s[i:])
				return b.String()
			}
			tok := s[i:j]
			rest := strings.TrimLeft(s[j:], " \t")
			switch {
			case strings.HasPrefix(rest, ":"):
				b.WriteString(jsonKeyStyle.Render(tok))
			default:
				b.WriteString(jsonStrStyle.Render(tok))
			}
			i = j
		case c == '-' || (c >= '0' && c <= '9'):
			j := i + 1
			for j < n && strings.ContainsRune("0123456789.eE+-", rune(s[j])) {
				j++
			}
			b.WriteString(jsonNumStyle.Render(s[i:j]))
			i = j
		case c == 't' || c == 'f' || c == 'n':
			j := i
			for j < n && s[j] >= 'a' && s[j] <= 'z' {
				j++
			}
			word := s[i:j]
			switch word {
			case "true", "false":
				b.WriteString(jsonBoolStyle.Render(word))
			case "null":
				b.WriteString(jsonNullStyle.Render(word))
			default:
				b.WriteString(word)
			}
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// filterLines mantém apenas as linhas que contêm a consulta (case-insensitive).
// Usada pela busca incremental dentro da resposta.
func filterLines(content, query string) string {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return content
	}
	lines := strings.Split(content, "\n")
	var kept []string
	for _, ln := range lines {
		if strings.Contains(strings.ToLower(ln), query) {
			kept = append(kept, ln)
		}
	}
	return strings.Join(kept, "\n")
}
