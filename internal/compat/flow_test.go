// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"strings"
	"testing"
)

func TestFlowCompilerRulesTagsCapabilitiesAndSource(t *testing.T) {
	source := `tag department
 id 100
 enum 1 engineering
 enum 2 sales
 default 1
;
cap support
 id 200
 accept;
;
accept;
`
	compiled, err := compileFlowRules(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(Arr(compiled["rules"])) != 1 || Num(Obj(compiled["capabilitiesByName"])["support"]) != 200 || Num(Obj(Obj(compiled["tagsByName"])["department"])["default"]) != 1 {
		t.Fatal(compiled)
	}
	a, c, owner, _ := newNetworkTestApp(t)
	networkCall(t, a, owner, "network.setFlowRule", Object{"nwid": networkTestID, "updateParams": Object{"flowRoute": source}})
	if len(Arr(c.networks[networkTestID]["capabilities"])) != 1 || len(Arr(c.networks[networkTestID]["tags"])) != 1 {
		t.Fatal(c.networks[networkTestID])
	}
	stored := networkCall(t, a, owner, "network.getFlowRule", Object{"nwid": networkTestID})
	if stored != source {
		t.Fatal("flow source did not round trip")
	}
	_, err = a.Call(context.Background(), owner, "network.setFlowRule", Object{"nwid": networkTestID, "updateParams": Object{"flowRoute": "accept unknown_selector 9;"}})
	networkExpectStatus(t, err, 400)
	if !strings.Contains(err.Error(), "line") {
		t.Fatal("compile error missing line", err)
	}
	if c.networkWrites != 1 {
		t.Fatal("invalid rule was sent to controller")
	}
	if _, err = compileFlowRules(context.Background(), defaultFlowRules); err != nil {
		t.Fatal("default flow does not compile", err)
	}
}

func TestFlowCompilerCancellationAndSizeLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := compileFlowRules(ctx, "accept;")
	if err == nil {
		t.Fatal("canceled compilation succeeded")
	}
	_, err = compileFlowRules(context.Background(), strings.Repeat("a", 256<<10+1))
	networkExpectStatus(t, err, 400)
}
