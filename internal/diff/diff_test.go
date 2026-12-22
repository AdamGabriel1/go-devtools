package diff

import (
	"encoding/json"
	"testing"
)

func TestJSON(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{`{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`, `[]`},
		{`{"a":1,"x y":null}`, `{"a":"1"}`, `[{"path":"$.a","kind":"changed","old":1,"new":"1"},{"path":"$[\"x y\"]","kind":"removed","old":null}]`},
		{`[{"id":1}]`, `[{"id":2},{}]`, `[{"path":"$[0].id","kind":"changed","old":1,"new":2},{"path":"$[1]","kind":"added","new":{}}]`},
		{`{"a":{}}`, `{"a":[]}`, `[{"path":"$.a","kind":"changed","old":{},"new":[]}]`},
		{`null`, `{"a":1}`, `[{"path":"$","kind":"changed","old":null,"new":{"a":1}}]`},
		{`9007199254740993`, `9007199254740992`, `[{"path":"$","kind":"changed","old":9007199254740993,"new":9007199254740992}]`},
	} {
		got, err := JSON([]byte(c.a), []byte(c.b))
		if err != nil {
			t.Fatal(err)
		}
		if s, _ := json.Marshal(got); string(s) != c.want {
			t.Errorf("%s x %s:\n veio %s\n quer %s", c.a, c.b, s, c.want)
		}
	}
	if _, err := JSON([]byte(`{"cortado":`), []byte(`{}`)); err != ErrNotJSON {
		t.Errorf("JSON truncado: %v", err)
	}
}
