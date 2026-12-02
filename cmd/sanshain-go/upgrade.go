package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/paxel/sanshain-go/v2/internal/api"
	"github.com/paxel/sanshain-go/v2/internal/config"
)

// yamlMove is a require of sanshain.yaml that moves: its index in requires,
// the new version and the endpoints that move to their replacement.
type yamlMove struct {
	index     int
	version   string
	endpoints []api.PlannedReplacement
}

// printUpgrades prints the upgrade proposals of a run: the alert cat once,
// then one line per Pin. Information, not a warning: strict does not fail.
func printUpgrades(upgrades []api.UpgradeProposal) {
	if len(upgrades) == 0 {
		return
	}
	fmt.Println(api.AlertCat)
	for _, u := range upgrades {
		fmt.Println(u.Notice())
	}
}

// handleUpgrade asks the upgrade plan for every require and moves
// sanshain.yaml as text, comments kept (sango-1012). It never commits.
func handleUpgrade(client *api.SanshainClient, cfg *config.SanshainConfig, configPath string) error {
	if len(cfg.Requires) == 0 {
		fmt.Println("Sanshain: sanshain.yaml has no requires to move.")
		return nil
	}
	requires := make([]api.PlanRequire, 0, len(cfg.Requires))
	for _, req := range cfg.Requires {
		endpoints := make([]api.PlannedEndpoint, 0, len(req.Endpoints))
		for _, e := range req.Endpoints {
			endpoints = append(endpoints, api.PlannedEndpoint{Method: e.Method, Path: e.Path})
		}
		requires = append(requires, api.PlanRequire{
			ProducerName: req.ServiceName,
			APIType:      req.CanonicalAPIType(),
			Version:      req.Version,
			Endpoints:    endpoints,
		})
	}
	plan, err := client.UpgradePlan(requires)
	if err != nil {
		return err
	}
	if plan == nil {
		printWarning("Sanshain has no upgrade plan (needs 2.20.0); sanshain.yaml unchanged")
		return nil
	}
	var moves []yamlMove
	for i, planned := range plan {
		if planned.Upgrade != nil && *planned.Upgrade != "" {
			moves = append(moves, yamlMove{index: i, version: *planned.Upgrade, endpoints: planned.Replaced})
		}
	}
	if len(moves) == 0 {
		fmt.Println("Sanshain: every require is on its newest compatible version.")
		return nil
	}
	text, err := os.ReadFile(configPath) //nolint:gosec // G304: the path is the --config flag
	if err != nil {
		return err
	}
	moved, err := applyYamlMoves(string(text), moves)
	if err != nil {
		return err
	}
	if err := os.WriteFile(configPath, []byte(moved), 0o600); err != nil { //nolint:gosec // G703: the path is the --config flag
		return err
	}
	fmt.Println(api.AlertCat)
	for _, m := range moves {
		planned := plan[m.index]
		fmt.Printf("%s %s -> %s\n", planned.ProducerName, planned.Version, m.version)
		for _, e := range m.endpoints {
			fmt.Printf("  %s %s -> %s %s\n", e.Method, e.Path, e.ReplacedBy.Method, e.ReplacedBy.Path)
		}
	}
	fmt.Printf("Sanshain: %s changed; review the diff and commit it.\n", configPath)
	return nil
}

// applyYamlMoves applies the moves to sanshain.yaml's text: only the values
// change, the comments, the order and the formatting stay.
func applyYamlMoves(text string, moves []yamlMove) (string, error) {
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	items := requireItems(lines)
	for _, m := range moves {
		if m.index < 0 || m.index >= len(items) {
			return "", fmt.Errorf("require %d is not in sanshain.yaml", m.index+1)
		}
		first, last := items[m.index][0], items[m.index][1]
		if _, err := replaceValue(lines, first, last, "version", "", m.version); err != nil {
			return "", err
		}
		for _, e := range m.endpoints {
			at, err := replaceValue(lines, first, last, "path", e.Path, e.ReplacedBy.Path)
			if err != nil {
				return "", err
			}
			if !strings.EqualFold(e.Method, e.ReplacedBy.Method) {
				if err := replaceMethodNear(lines, first, last, at, e.Method, e.ReplacedBy.Method); err != nil {
					return "", err
				}
			}
		}
	}
	return strings.Join(lines, newline), nil
}

// isTopLevelKey reports whether a line opens a top-level key.
func isTopLevelKey(line string) bool {
	if line == "" {
		return false
	}
	c := line[0]
	if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' {
		return false
	}
	key, _, found := strings.Cut(line, ":")
	return found && !strings.ContainsAny(key, " \t#")
}

// requireItems returns the [first, last) line ranges of the items of the
// top-level requires list.
func requireItems(lines []string) [][2]int {
	start := -1
	for i, l := range lines {
		if isTopLevelKey(l) && strings.HasPrefix(l, "requires") {
			start = i + 1
			break
		}
	}
	var items [][2]int
	if start < 0 {
		return items
	}
	itemIndent, current, end := -1, -1, len(lines)
	for i := start; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if isTopLevelKey(lines[i]) {
			end = i
			break
		}
		if strings.HasPrefix(trimmed, "-") {
			indent := len(lines[i]) - len(trimmed)
			if itemIndent < 0 {
				itemIndent = indent
			}
			if indent == itemIndent {
				if current >= 0 {
					items = append(items, [2]int{current, i})
				}
				current = i
			}
		}
	}
	if current >= 0 {
		items = append(items, [2]int{current, end})
	}
	return items
}

// valueSpan finds where the value of key: starts and ends on a line; with
// old, only that literal value counts.
func valueSpan(line, key, old string) (int, int, bool) {
	from := 0
	for {
		found := strings.Index(line[from:], key)
		if found < 0 {
			return 0, 0, false
		}
		at := from + found
		from = at + len(key)
		if at > 0 {
			prev := line[at-1]
			if prev == '_' || (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') {
				continue
			}
		}
		rest := strings.TrimLeft(line[from:], " \t")
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		value := strings.TrimLeft(rest[1:], " \t")
		value = strings.TrimLeft(value, "\"'")
		start := len(line) - len(value)
		var length int
		if old != "" {
			if !strings.HasPrefix(value, old) {
				continue
			}
			if next := value[len(old):]; next != "" && !strings.ContainsAny(next[:1], "\"' ,}#\t") {
				continue
			}
			length = len(old)
		} else {
			length = strings.IndexAny(value, "\"' ,}#\t")
			if length < 0 {
				length = len(value)
			}
		}
		if length == 0 {
			continue
		}
		return start, start + length, true
	}
}

func replaceValue(lines []string, first, last int, key, old, value string) (int, error) {
	for i := first; i < last && i < len(lines); i++ {
		if start, end, ok := valueSpan(lines[i], key, old); ok {
			lines[i] = lines[i][:start] + value + lines[i][end:]
			return i, nil
		}
	}
	what := key
	if old != "" {
		what += " " + old
	}
	return 0, fmt.Errorf("%s is not in require %s", what, strings.TrimSpace(lines[first]))
}

// replaceMethodNear changes the method of the endpoint whose path is on line
// at: the same line, else the lines next to it.
func replaceMethodNear(lines []string, first, last, at int, method, value string) error {
	for _, i := range []int{at, at - 1, at + 1, at - 2, at + 2} {
		if i < first || i >= last || i >= len(lines) {
			continue
		}
		if start, end, ok := valueSpan(lines[i], "method", ""); ok && strings.EqualFold(lines[i][start:end], method) {
			lines[i] = lines[i][:start] + value + lines[i][end:]
			return nil
		}
	}
	return errors.New("method " + method + " next to path is not in require " + strings.TrimSpace(lines[first]))
}
