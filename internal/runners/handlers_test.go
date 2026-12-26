// SPDX-License-Identifier: Elastic-2.0

package runners

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The answer carries the box only for a runner that said something about it.
func TestToAPICarriesTheBox(t *testing.T) {
	t.Parallel()
	off, reason := "off", "bwrap is missing"
	for _, c := range []struct {
		name string
		row  sqlcgen.RunnersPublic
		want string
	}{
		{"said nothing", sqlcgen.RunnersPublic{}, ""},
		{"off", sqlcgen.RunnersPublic{BoundaryState: &off, BoundaryReason: &reason}, `"boundary":{"reason":"bwrap is missing","state":"off"}`},
	} {
		data, err := json.Marshal(toAPI(c.row, nil, false, nil, false, sqlcgen.CountLiveWorkByRunnerRow{}, nil))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(data); (c.want == "" && strings.Contains(got, `"boundary"`)) || !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}

func TestToAPICarriesThePlatform(t *testing.T) {
	t.Parallel()
	wsl := "wsl"
	for _, c := range []struct {
		row  sqlcgen.RunnersPublic
		want string
	}{
		{sqlcgen.RunnersPublic{}, `"platform":null`},
		{sqlcgen.RunnersPublic{Platform: &wsl}, `"platform":"wsl"`},
	} {
		data, err := json.Marshal(toAPI(c.row, nil, false, nil, false, sqlcgen.CountLiveWorkByRunnerRow{}, nil))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), c.want) {
			t.Errorf("want %s: %s", c.want, data)
		}
	}
}
