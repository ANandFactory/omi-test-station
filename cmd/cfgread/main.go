package main

import (
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cfgread [--root FILE] [--rev FILE] KEY.PATH")
		os.Exit(1)
	}

	var root, rev, keypath string
	for i := 1; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--root":
			i++
			if i < len(os.Args) {
				root = os.Args[i]
			}
		case "--rev":
			i++
			if i < len(os.Args) {
				rev = os.Args[i]
			}
		default:
			keypath = os.Args[i]
		}
	}

	merged := map[string]interface{}{}
	if root != "" {
		loadYAML(root, merged)
	}
	if rev != "" {
		loadYAML(rev, merged)
	}

	val := lookup(merged, strings.Split(keypath, "."))
	if val != "" {
		fmt.Print(val)
	}
}

func loadYAML(path string, dst map[string]interface{}) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var m map[string]interface{}
	if yaml.Unmarshal(data, &m) != nil {
		return
	}
	deepMerge(dst, m)
}

func deepMerge(dst, src map[string]interface{}) {
	for k, sv := range src {
		dv, exists := dst[k]
		if exists {
			dm, dok := dv.(map[string]interface{})
			sm, sok := sv.(map[string]interface{})
			if dok && sok {
				deepMerge(dm, sm)
				continue
			}
		}
		dst[k] = sv
	}
}

func lookup(m map[string]interface{}, keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	val, ok := m[keys[0]]
	if !ok {
		return ""
	}
	if len(keys) == 1 {
		return fmt.Sprintf("%v", val)
	}
	sub, ok := val.(map[string]interface{})
	if !ok {
		return ""
	}
	return lookup(sub, keys[1:])
}
