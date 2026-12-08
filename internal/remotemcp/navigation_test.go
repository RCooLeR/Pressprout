package remotemcp

import (
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"strings"
	"testing"
)

func TestNavigationToolArgumentsAndBounds(t *testing.T) {
	for _, test := range []struct{ op, raw string }{
		{"listNavigationMenus", `{"locale":"en","limit":1}`},
		{"getNavigationMenu", `{"locale":"en","key":"primary"}`},
		{"saveNavigationMenu", `{"locale":"en","key":"primary","if_match":"\"0\"","entries":[]}`},
		{"saveNavigationMenu", `{"locale":"en","key":"primary","if_match":"\"0\"","name":null,"entries":[]}`},
	} {
		if _, err := parseNavigationInput(test.op, []byte(test.raw)); err != nil {
			t.Fatalf("valid input rejected: %s", test.raw)
		}
	}
	for _, test := range []struct{ op, raw string }{
		{"listNavigationMenus", `{"locale":"en","key":"primary"}`},
		{"getNavigationMenu", `{"locale":"en","key":"primary","site_id":"other"}`},
		{"saveNavigationMenu", `{"locale":"en","key":"primary","if_match":"\"0\"","entries":null}`},
		{"saveNavigationMenu", `{"locale":"en","key":"primary","if_match":"\"0\"","entries":[],"locale":"uk"}`},
		{"saveNavigationMenu", `{"locale":"en","key":"primary","if_match":"\"0\"","entries":[{"label":"x","unknown":true}]}`},
		{"saveNavigationMenu", strings.Repeat(" ", navigationservice.InputLimit) + `{}`},
	} {
		if _, err := parseNavigationInput(test.op, []byte(test.raw)); err == nil {
			t.Fatalf("invalid input accepted: %s", test.op)
		}
	}
	for _, op := range []string{"listNavigationMenus", "getNavigationMenu"} {
		raw := `{"locale":"en"}`
		if op == "getNavigationMenu" {
			raw = `{"locale":"en","key":"primary"}`
		}
		raw = strings.Repeat(" ", 64<<10) + raw
		if _, err := parseNavigationInput(op, []byte(raw)); err == nil {
			t.Fatal("read parser accepted native-sized input", op)
		}
	}
	largeSave := strings.Repeat(" ", 64<<10) + `{"locale":"en","key":"primary","if_match":"\"0\"","entries":[]}`
	if _, err := parseNavigationInput("saveNavigationMenu", []byte(largeSave)); err != nil {
		t.Fatal("save lost native-size input", err)
	}
	read, _ := machineops.New([]string{"getNavigationMenu"})
	write, _ := machineops.New([]string{"saveNavigationMenu"})
	if maxSiteRequest(read) >= navigationservice.InputLimit || maxSiteRequest(write) != navigationservice.InputLimit+(64<<10) {
		t.Fatal("large request boundary widened")
	}
}
