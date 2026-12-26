package export

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestExportCSVFlatArray(t *testing.T) {
	data := []byte(`[
                {"id": 1, "name": "Ana", "active": true},
                {"id": 2, "name": "Bob", "active": false}
        ]`)
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	got := out.String()
	want := "active,id,name\ntrue,1,Ana\nfalse,2,Bob\n"
	if got != want {
		t.Errorf("CSV:\ngot  %q\nwant %q", got, want)
	}
}

func TestExportCSVNestedFlatten(t *testing.T) {
	data := []byte(`[{"user": {"id": 7, "address": {"city": "Manaus"}}, "tags": [1,2]}]`)
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "tags,user.address.city,user.id\n") {
		t.Errorf("cabeçalho inesperado: %q", got)
	}
	if !strings.Contains(got, "Manaus,7") {
		t.Errorf("valores achatados ausentes: %q", got)
	}
	if !strings.Contains(got, `"[1,2]",`) {
		t.Errorf("array aninhado esperado na célula: %q", got)
	}
}

func TestExportCSVNullBecomesEmpty(t *testing.T) {
	data := []byte(`[{"a": null, "b": "x"}]`)
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if out.String() != "a,b\n,x\n" {
		t.Errorf("CSV = %q", out.String())
	}
}

func TestExportCSVObjectRoot(t *testing.T) {
	data := []byte(`{"total": 2, "ok": true}`)
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if out.String() != "ok,total\ntrue,2\n" {
		t.Errorf("CSV = %q", out.String())
	}
}

func TestExportCSVObjectWithItemsArray(t *testing.T) {
	data := []byte(`{"items": [{"sku": "A1"}, {"sku": "B2"}]}`)
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if out.String() != "sku\nA1\nB2\n" {
		t.Errorf("CSV = %q", out.String())
	}
}

func TestExportCSVErrors(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"json inválido", `{oops`, "JSON inválido"},
		{"raiz escalar", `42`, "array ou objeto"},
		{"array vazio", `[]`, "vazio"},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		err := ExportCSV(&out, []byte(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want contendo %q", tc.name, err, tc.want)
		}
	}
}

func TestExportCSVColumnCollision(t *testing.T) {
	var out bytes.Buffer
	err := ExportCSV(&out, []byte(`[{"a": {"b": 1}, "a.b": 2}]`))
	if err == nil || !strings.Contains(err.Error(), "colisão") {
		t.Errorf("esperava erro de colisão, got %v", err)
	}
}

func TestExportCSVLargeRows(t *testing.T) {
	// 5.000 registros: todos exportados.
	rows := make([]string, 0, 5000)
	for i := 0; i < 5000; i++ {
		b, _ := json.Marshal(map[string]any{"id": i, "name": "n"})
		rows = append(rows, string(b))
	}
	data := []byte("[" + strings.Join(rows, ",") + "]")
	var out bytes.Buffer
	if err := ExportCSV(&out, data); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	lines := strings.Count(out.String(), "\n")
	if lines != 5001 {
		t.Errorf("linhas = %d, want 5001", lines)
	}
}

func TestExportJSON(t *testing.T) {
	var out bytes.Buffer
	if err := ExportJSON(&out, []byte(`{"a":1,"b":[true,null]}`)); err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("saída não é JSON válido: %v", err)
	}
	if !strings.Contains(out.String(), "\n") {
		t.Errorf("esperava pretty-print com quebras: %q", out.String())
	}
}

func TestExportJSONInvalid(t *testing.T) {
	var out bytes.Buffer
	if err := ExportJSON(&out, []byte(`{`)); err == nil {
		t.Error("esperava erro para JSON inválido")
	}
}

func TestValidateFormat(t *testing.T) {
	if !ValidateFormat("csv") || !ValidateFormat("JSON") {
		t.Error("formatos válidos rejeitados")
	}
	if ValidateFormat("xml") {
		t.Error("xml deveria ser inválido")
	}
}
