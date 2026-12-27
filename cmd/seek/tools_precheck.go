package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/whyiyhw/seek/internal/mcpconfig"
	"github.com/whyiyhw/seek/internal/tools"
)

// ⚠ Maintenance contract: every NEW reg.Add below the MCP block in run() must
// land its tool name here too, or `--tools <new-name>` starts exiting 2 before
// MCP ever loads.
var postMCPTBuiltInTools = []string{
	"memory_recall",   // memorytool.NewRecall, run() ~M-layer block
	"memory_remember", // memorytool.NewRemember
	"memory_archive",  // memorytool.NewArchive
	"memory_amend",    // memorytool.NewAmend
	"agent",           // agenttool.New — the subagent dispatcher
	"plan",            // plantool — plan-mode progress tool
	"propose",         // propose — plan-mode confirmation tool
	"memory_observe",  // memorytool.NewObserve — gated on auto-distill
}

// checkToolsWhitelistPreMCP rejects an impossible -tools value before MCP
// servers fork. It must never reject what the post-load check would accept, so
// any name MCP might supply (configured prefix, or a "prefix": false server)
// is deferred.
func checkToolsWhitelistPreMCP(flagVal string, reg *tools.Registry, mcpCfg mcpconfig.Config) error {
	names := parseToolsFlag(flagVal)
	if len(names) == 0 {
		return nil
	}
	// The "none" sentinel is applyToolsWhitelist's to judge, so the whole
	// value is deferred.
	if slices.Contains(names, "none") {
		return nil
	}
	known := make(map[string]bool, len(postMCPTBuiltInTools))
	for _, n := range reg.Names() {
		known[n] = true
	}
	for _, n := range postMCPTBuiltInTools {
		known[n] = true
	}
	anyBareNames := false
	var prefixes []string
	for server, e := range mcpCfg.MCPServers {
		if !e.UsePrefix() {
			anyBareNames = true
			continue
		}
		prefixes = append(prefixes, server+"__")
	}
	var unknown []string
	for _, n := range names {
		if known[n] {
			continue
		}
		if anyBareNames {
			continue // a prefix-less server may register any bare name
		}
		deferred := slices.ContainsFunc(prefixes, func(p string) bool {
			return strings.HasPrefix(n, p)
		})
		if !deferred {
			unknown = append(unknown, n)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	avail := append(reg.Names(), postMCPTBuiltInTools...)
	slices.Sort(avail)
	fmt.Fprintf(os.Stderr, "-tools: unknown tool(s): %s\n", strings.Join(unknown, ", "))
	fmt.Fprintf(os.Stderr, "available tools: %s\n", strings.Join(avail, ", "))
	return errToolsUsage
}
