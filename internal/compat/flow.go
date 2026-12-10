// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/dop251/goja"
)

//go:embed flow-rule-compiler.js
var flowCompilerSource string
var flowProgramOnce sync.Once
var flowProgram *goja.Program
var flowProgramError error

const defaultFlowRules = `# Allow IPv4, ARP and IPv6 traffic; behave as an Ethernet switch.
drop
  not ethertype ipv4
  and not ethertype arp
  and not ethertype ipv6
;
# Uncomment to prevent unmanaged IP addresses (also affects bridging).
# drop not chr ipauth;
accept;
`

func compileFlowRules(ctx context.Context, source string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(source) > 256<<10 {
		return nil, Fail(400, "BAD_REQUEST", "Flow rules source exceeds 256 KiB")
	}
	flowProgramOnce.Do(func() {
		flowProgram, flowProgramError = goja.Compile("zerotier-rule-compiler.js", flowCompilerSource, true)
	})
	if flowProgramError != nil {
		return nil, flowProgramError
	}
	runtime := goja.New()
	if err := runtime.Set("console", map[string]any{"log": func(...any) {}}); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { runtime.Interrupt(ctx.Err()) })
	defer stop()
	timer := time.AfterFunc(2*time.Second, func() { runtime.Interrupt("Flow rule compilation exceeded two seconds") })
	defer timer.Stop()
	if _, err := runtime.RunProgram(flowProgram); err != nil {
		return nil, Fail(400, "BAD_REQUEST", "Cannot initialize flow rule compiler")
	}
	if err := runtime.Set("__source", source); err != nil {
		return nil, err
	}
	value, err := runtime.RunString(`var rules=[],caps={},tags={};var compileError=ZTCompileRules(__source,rules,caps,tags);var capabilities=[],capabilitiesByName={},tagList=[];Object.keys(caps).sort().forEach(function(name){capabilities.push(caps[name]);capabilitiesByName[name]=caps[name].id;});Object.keys(tags).sort().forEach(function(name){var tag=tags[name];tagList.push({id:tag.id,default:typeof tag.default==='undefined'?null:tag.default});});JSON.stringify({error:compileError,rules:rules,capabilities:capabilities,tags:tagList,capabilitiesByName:capabilitiesByName,tagsByName:tags});`)
	if err != nil {
		return nil, Fail(400, "BAD_REQUEST", "Flow rule compilation failed or exceeded its execution limit")
	}
	var result Object
	if err := json.Unmarshal([]byte(value.String()), &result); err != nil {
		return nil, err
	}
	if result["error"] != nil {
		detail := Arr(result["error"])
		line, column, message := "0", "0", "Unknown parse error"
		if len(detail) >= 3 {
			line, column, message = Str(detail[0]), Str(detail[1]), Str(detail[2])
		}
		raw, _ := json.Marshal(Object{"error": fmt.Sprintf("ERROR parsing Flow Rules at line %s column %s: %s", line, column, message), "line": Num(line)})
		return nil, Fail(400, "BAD_REQUEST", string(raw))
	}
	delete(result, "error")
	return result, nil
}

func (a *App) RegisterFlows() {
	a.Register("network.setFlowRule", true, "authenticated", a.setFlowRules)
	a.Register("network.getFlowRule", true, "authenticated", a.getFlowRules)
}

func (a *App) setFlowRules(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "USER", true)
	if err != nil {
		return nil, err
	}
	source, ok := Obj(input["updateParams"])["flowRoute"].(string)
	if !ok {
		return nil, Fail(400, "BAD_REQUEST", "Flow rule source is required")
	}
	compiled, err := compileFlowRules(ctx, source)
	if err != nil {
		return nil, err
	}
	nwid, central := Str(input["nwid"]), Bool(input["central"])
	patch := Copy(compiled)
	patch["rulesSource"] = "#"
	if central {
		patch["rulesSource"] = source
	}
	result, err := a.updateNetworkCore(ctx, actor, nwid, central, patch)
	if err != nil {
		return nil, err
	}
	if !central {
		if err := a.PatchDoc(ctx, "network", nwid, Object{"flowRule": source, "tagsByName": compiled["tagsByName"], "capabilitiesByName": compiled["capabilitiesByName"], "updatedAt": Now()}); err != nil {
			return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller accepted the rules, but their source could not be saved")
		}
	}
	a.networkChanged(ctx, actor, meta, nwid, Object{"rulesSource": source})
	if central {
		return result, nil
	}
	saved, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return nil, err
	}
	return []Object{saved}, nil
}

func (a *App) getFlowRules(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "READ_ONLY", false)
	if err != nil {
		return nil, err
	}
	if Bool(input["reset"]) {
		return defaultFlowRules, nil
	}
	if Bool(input["central"]) {
		network, err := a.getNetworkCore(ctx, actor, Str(input["nwid"]), true)
		if err != nil {
			return nil, err
		}
		if source := Str(network["rulesSource"]); source != "" {
			return source, nil
		}
	}
	if source := Str(meta["flowRule"]); source != "" {
		return source, nil
	}
	return defaultFlowRules, nil
}
