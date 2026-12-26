// Package diff compara dois corpos JSON campo a campo.
package diff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
)

// Tipos de mudança.
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// Change é uma diferença. Path usa a notação $.itens[0].nome; Old e New são JSON.
type Change struct {
	Path string          `json:"path"`
	Kind string          `json:"kind"`
	Old  json.RawMessage `json:"old,omitempty"`
	New  json.RawMessage `json:"new,omitempty"`
}

// ErrNotJSON indica um corpo que não é JSON completo.
var ErrNotJSON = errors.New("a comparação exige duas respostas em JSON completo")

// JSON devolve as diferenças de a para b, em ordem estável.
// shortcut: listas são comparadas por posição; um item inserido no início muda
// todos os seguintes. Alinhar por chave quando isso atrapalhar.
func JSON(a, b []byte) ([]Change, error) {
	x, err := decode(a)
	if err != nil {
		return nil, err
	}
	y, err := decode(b)
	if err != nil {
		return nil, err
	}
	out := []Change{}
	compare("$", x, y, &out)
	return out, nil
}

func decode(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // preserva inteiros acima de 2^53
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, ErrNotJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, ErrNotJSON
	}
	return v, nil
}

func compare(path string, a, b any, out *[]Change) {
	switch x := a.(type) {
	case map[string]any:
		if y, ok := b.(map[string]any); ok {
			keys := map[string]bool{}
			for k := range x {
				keys[k] = true
			}
			for k := range y {
				keys[k] = true
			}
			for _, k := range slices.Sorted(maps.Keys(keys)) {
				va, inA := x[k]
				vb, inB := y[k]
				step(path+field(k), va, vb, inA, inB, out)
			}
			return
		}
	case []any:
		if y, ok := b.([]any); ok {
			for i := range max(len(x), len(y)) {
				var va, vb any
				if i < len(x) {
					va = x[i]
				}
				if i < len(y) {
					vb = y[i]
				}
				step(fmt.Sprintf("%s[%d]", path, i), va, vb, i < len(x), i < len(y), out)
			}
			return
		}
	default:
		// Escalares são comparáveis; se b for lista ou objeto, os tipos já diferem.
		switch b.(type) {
		case map[string]any, []any:
		default:
			if a == b {
				return
			}
		}
	}
	*out = append(*out, Change{Path: path, Kind: Changed, Old: raw(a), New: raw(b)})
}

func step(path string, a, b any, inA, inB bool, out *[]Change) {
	switch {
	case !inA:
		*out = append(*out, Change{Path: path, Kind: Added, New: raw(b)})
	case !inB:
		*out = append(*out, Change{Path: path, Kind: Removed, Old: raw(a)})
	default:
		compare(path, a, b, out)
	}
}

func field(k string) string {
	for i, r := range k {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return "[" + strconv.Quote(k) + "]"
		}
	}
	if k == "" {
		return `[""]`
	}
	return "." + k
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v) // veio de um JSON: sempre serializa
	return b
}
