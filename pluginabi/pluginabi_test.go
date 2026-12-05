package pluginabi

import (
	"bytes"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	req, err := ReadRequest(strings.NewReader(`{"v":1,"lang":"bars","id":"b","name":"b","body":"a 1","attrs":{"x":"y"},"want":["image/svg+xml","text/plain"],"look":{"width":640},"settings":{"sort":"descending","top":5,"labels":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if req.V != Version || req.Lang != "bars" || req.Attrs["x"] != "y" || req.Look.Width != 640 || !req.Wants(SVG) || req.Wants(PNG) ||
		req.SettingString("sort") != "descending" || req.SettingInt("top") != 5 || !req.SettingBool("labels") || req.SettingBool("sort") || req.SettingInt("none") != 0 {
		t.Errorf("%+v", req)
	}
	var b bytes.Buffer
	if err := WriteResponse(&b, Response{Type: Text, Data: "a", Events: []Event{{Name: "drew", Fields: map[string]any{"n": 1}}}}); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), `{"type":"text/plain","data":"a","events":[{"name":"drew","fields":{"n":1}}]}`+"\n"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
