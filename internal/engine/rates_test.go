package engine

import "testing"

func TestServerRates(t *testing.T) {
	rows := serverRates([]byte(`[[{"servers":[{"uri":"secret","downloadSpeed":"2"},{"uri":"secret","downloadSpeed":"1"},{"uri":"other","downloadSpeed":"4"}]}]]`))
	if len(rows) != 3 || rows[0].Speed != 2 || rows[1].Source != 1 || rows[2].Source != 2 || serverRates([]byte(`{"code":1}`)) != nil {
		t.Fatal(rows)
	}
}
