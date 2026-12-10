package agent

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Where the model of Hermes is served, read from Hermes's own files.
//
// Hermes's API names the model a profile uses, but not the address it is asked at. For a server
// the user listed as an endpoint of their own, the address stands in that list. For one of
// Hermes's built-in providers that was pointed at a server of the user's own, such as
// "LM Studio" with an address in the home network, it stands only in the settings file of the
// profile, or in the file of environment values next to it. Without the address a model on the
// user's own server would be taken for a cloud model. Only the few lines needed are read: the
// model's name, its provider and its address. No key is read.

// hermesHome is the folder Hermes keeps the settings of a profile in. profile "" is the main one.
func hermesHome(profile string) string {
	home := os.Getenv("HERMES_HOME")
	if home == "" {
		if runtime.GOOS == "windows" {
			if d := os.Getenv("LOCALAPPDATA"); d != "" {
				home = filepath.Join(d, "hermes")
			}
		}
		if home == "" {
			if d, err := os.UserHomeDir(); err == nil {
				home = filepath.Join(d, ".hermes")
			}
		}
	}
	if home == "" {
		return ""
	}
	if profile != "" {
		return filepath.Join(home, "profiles", profile)
	}
	return home
}

// plainValue takes the quotes and a trailing remark off a value of a settings file.
func plainValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// modelBlock reads the block "model:" of a settings file of Hermes: the lines under it that are
// set in from the margin, as "key: value".
func modelBlock(file string) map[string]string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string]string{}
	inside := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			if inside {
				break
			}
			inside = line == "model:"
			continue
		}
		if !inside {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			out[strings.TrimSpace(key)] = plainValue(value)
		}
	}
	return out
}

// envValue reads one value of the file of environment values of a profile.
func envValue(file, name string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(sc.Text()), "export ")), "=")
		if ok && strings.TrimSpace(key) == name {
			return plainValue(value)
		}
	}
	return ""
}

// builtInAddress names, for a built-in provider of Hermes that serves from the user's own
// computers, the environment value that holds its address and the address it has otherwise.
var builtInAddress = map[string][2]string{
	"lmstudio": {"LM_BASE_URL", "http://127.0.0.1:1234/v1"},
}

// fileModelBase tells from the files of a profile where the model named model is served.
// It answers "" when the files name another model, or no address.
func fileModelBase(home, model string) string {
	if home == "" || model == "" {
		return ""
	}
	block := modelBlock(filepath.Join(home, "config.yaml"))
	if block["default"] != model {
		return ""
	}
	if base := block["base_url"]; base != "" {
		return base
	}
	if known, ok := builtInAddress[strings.ToLower(block["provider"])]; ok {
		if base := envValue(filepath.Join(home, ".env"), known[0]); base != "" {
			return base
		}
		return known[1]
	}
	return ""
}

// withModelBase adds to the settings Hermes's API gave the address of the profile's model, when
// the API named the model alone and no endpoint of the user's own serves a model of that name.
func withModelBase(config []byte, home string) []byte {
	base, model, _ := modelEndpoint(config)
	if base != "" || model == "" {
		return config
	}
	base = fileModelBase(home, model)
	if base == "" {
		return config
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(config, &all) != nil {
		return config
	}
	block, _ := json.Marshal(map[string]string{"default": model, "base_url": base})
	all["model"] = block
	out, err := json.Marshal(all)
	if err != nil {
		return config
	}
	return out
}
