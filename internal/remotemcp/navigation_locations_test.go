package remotemcp

import (
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"strings"
	"testing"
)

func TestNavigationLocationToolArguments(t *testing.T) {
	for _, tc := range []struct{ op, raw string }{
		{"getNavigationLocations", `{"locale":"en"}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[{"location":"retained","menu_key":""}]}`},
		{"deleteNavigationMenu", `{"locale":"en","key":"main","if_match":"\"1\""}`},
	} {
		if _, err := parseNavigationInput(tc.op, []byte(tc.raw)); err != nil {
			t.Fatal("valid input rejected", tc, err)
		}
	}
	for _, tc := range []struct{ op, raw string }{
		{"getNavigationLocations", `{"locale":"en","key":"main"}`},
		{"getNavigationLocations", `{"locale":"en","theme":"caller"}`},
		{"getNavigationLocations", `{"locale":"en","site_id":"caller"}`},
		{"assignNavigationLocations", `{"locale":"en"}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":null}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[null]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[{"location":"header"}]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[{"location":"header","menu_key":null}]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[{"location":null,"menu_key":"main"}]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[],"if_match":"\"0\""}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[],"assignments":[]}`},
		{"assignNavigationLocations", `{"locale":"en","assignments":[{"location":"primary","menu_key":"main","host_id":"caller"}]}`},
		{"assignNavigationLocations", strings.Repeat(" ", navigationservice.LocationsInputLimit) + `{"locale":"en","assignments":[]}`},
		{"deleteNavigationMenu", `{"locale":"en","key":"main"}`},
		{"deleteNavigationMenu", `{"locale":"en","key":"main","if_match":null}`},
		{"deleteNavigationMenu", `{"locale":"en","key":"main","if_match":"\"1\"","entries":[]}`},
		{"deleteNavigationMenu", `{"locale":"en","key":"main","if_match":"\"1\"","admin_email":null}`},
	} {
		if _, err := parseNavigationInput(tc.op, []byte(tc.raw)); err == nil {
			t.Fatal("invalid input accepted", tc)
		}
	}
}
