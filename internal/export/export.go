// Package export exporta corpos de resposta JSON para CSV (achatando arrays)
// ou para JSON formatado, em modo streaming linha a linha.
package export

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// maxCellLimit protege o CSV de células gigantes provenientes de valores aninhados.
const maxCellLimit = 1 << 20

// Format aceito pela exportação.
const (
	FormatCSV  = "csv"
	FormatJSON = "json"
)

// ValidateFormat confere se o formato informado é suportado.
func ValidateFormat(f string) bool {
	switch strings.ToLower(f) {
	case FormatCSV, FormatJSON:
		return true
	}
	return false
}

// ExportJSON escreve o JSON de entrada formatado (pretty-print) em w.
// JSON inválido gera erro — nunca pânico.
func ExportJSON(w io.Writer, data []byte) error {
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return fmt.Errorf("JSON inválido: %w", err)
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return fmt.Errorf("escrevendo saída: %w", err)
	}
	_, _ = w.Write([]byte("\n"))
	return nil
}

// ExportCSV achata um array JSON (ou um objeto único) e escreve CSV em w.
// Objetos aninhados são achatados com notação de ponto ("user.address.city")
// e arrays aninhados viram JSON compacto dentro da célula. Os registros são
// achatados em memória (é preciso conhecer todas as colunas antes do
// cabeçalho); a escrita do CSV é feita e liberada linha a linha.
// Erro se duas chaves diferentes gerarem o mesmo nome de coluna.
func ExportCSV(w io.Writer, data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var first any
	if err := dec.Decode(&first); err != nil {
		return fmt.Errorf("JSON inválido: %w", err)
	}

	rows, err := rowsOf(first)
	if err != nil {
		return err
	}

	// Colunas = união das chaves na ordem em que aparecem pela primeira vez.
	var cols []string
	seen := map[string]bool{}
	for _, row := range rows {
		for _, k := range row.keys {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	if len(cols) == 0 {
		return fmt.Errorf("nada a exportar: o JSON não contém registros")
	}

	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return fmt.Errorf("escrevendo cabeçalho CSV: %w", err)
	}
	for _, row := range rows {
		record := make([]string, len(cols))
		for i, col := range cols {
			record[i] = row.values[col]
		}
		if err := cw.Write(record); err != nil {
			return fmt.Errorf("escrevendo linha CSV: %w", err)
		}
		cw.Flush() // streaming: libera memória linha a linha
		if err := cw.Error(); err != nil {
			return fmt.Errorf("liberando CSV: %w", err)
		}
	}
	cw.Flush()
	return cw.Error()
}

// flatRow guarda as colunas (em ordem de aparição) e os valores de uma linha.
type flatRow struct {
	keys   []string
	values map[string]string
}

// rowsOf decide o formato das linhas a partir da raiz do JSON.
func rowsOf(root any) ([]flatRow, error) {
	switch v := root.(type) {
	case []any:
		if len(v) == 0 {
			return nil, fmt.Errorf("o array JSON está vazio: nada a exportar")
		}
		out := make([]flatRow, 0, len(v))
		for i, item := range v {
			m, err := asMap(item)
			if err != nil {
				return nil, fmt.Errorf("elemento %d do array raiz: %w", i, err)
			}
			out = append(out, m)
		}
		return out, nil
	case map[string]any:
		// Raiz é um objeto: se tiver exatamente um campo que é array de objetos,
		// exporta esse array (padrão comum: {"data": [...]}, {"items": [...]}).
		for _, key := range []string{"data", "items", "results"} {
			if arr, ok := v[key].([]any); ok && len(v) == 1 && len(arr) > 0 {
				return rowsOf(arr)
			}
		}
		row, err := asMap(v)
		if err != nil {
			return nil, err
		}
		return []flatRow{row}, nil
	default:
		return nil, fmt.Errorf("JSON raiz deve ser um array ou objeto, recebido: %s", jsonKind(root))
	}
}

// asMap achata um objeto; registros escalares viram a coluna "value".
func asMap(v any) (flatRow, error) {
	out := flatRow{values: map[string]string{}}
	if t, ok := v.(map[string]any); ok {
		if err := flatten("", t, out.values, &out.keys); err != nil {
			return out, err
		}
		return out, nil
	}
	if err := setValue(out.values, &out.keys, "value", scalarString(v)); err != nil {
		return out, err
	}
	return out, nil
}

// setValue grava uma célula; erro se a coluna já existir (chaves "a.b" e {"a":{"b"}} colidiriam).
func setValue(values map[string]string, order *[]string, key, val string) error {
	if _, exists := values[key]; exists {
		return fmt.Errorf("colisão de colunas: %q aparece duas vezes no mesmo registro", key)
	}
	*order = append(*order, key)
	values[key] = val
	return nil
}

// flatten achata recursivamente um objeto, usando prefixo com notação de ponto.
// As chaves são percorridas em ordem alfabética para gerar colunas determinísticas.
func flatten(prefix string, obj map[string]any, values map[string]string, order *[]string) error {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := obj[k]
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch child := v.(type) {
		case map[string]any:
			if err := flatten(key, child, values, order); err != nil {
				return err
			}
		case []any:
			compact, _ := json.Marshal(child)
			if len(compact) > maxCellLimit {
				compact = compact[:maxCellLimit]
			}
			if err := setValue(values, order, key, string(compact)); err != nil {
				return err
			}
		default:
			if err := setValue(values, order, key, scalarString(v)); err != nil {
				return err
			}
		}
	}
	return nil
}

// scalarString converte valores folha do JSON para texto de célula.
func scalarString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprintf("%v", t)
		}
		return string(b)
	}
}

// jsonKind descreve o tipo do valor raiz em mensagens de erro.
func jsonKind(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case json.Number:
		return "número"
	case bool:
		return "booleano"
	case nil:
		return "null"
	case []any:
		return "array"
	case map[string]any:
		return "objeto"
	default:
		return "desconhecido"
	}
}
