package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// The engine presets, borrowed from willy (MIT). PresetClaudeCode runs the Claude Code program; every
// other preset talks to an OpenAI-compatible server at engine.base_url.
const (
	PresetOllama     = "ollama"
	PresetLMStudio   = "lmstudio"
	PresetLlamaCpp   = "llamacpp"
	PresetClaudeCode = "claude-code"
	PresetOpenAI     = "openai"
	PresetXAI        = "xai"
	PresetCustom     = "custom"
)

// Engine says which model answers questions and writes briefs.
type Engine struct {
	Preset        string `toml:"preset"`         // ollama (default), lmstudio, llamacpp, claude-code, openai, xai, custom
	BaseURL       string `toml:"base_url"`       // the server's address, for example http://127.0.0.1:11434/v1
	Model         string `toml:"model"`          // the model name the server knows
	APIKeyEnv     string `toml:"api_key_env"`    // the NAME of the environment variable holding the API key; never the key
	LocalOnly     bool   `toml:"local_only"`     // refuse to send any text off this computer
	ContextTokens int    `toml:"context_tokens"` // the model's context window; 0 = not limited by sully
	Tools         bool   `toml:"tools"`          // an engine that is not on this computer may read message text (read_message)
}

// Preset is a known engine: a name, what it is, and the settings it fills in.
type Preset struct {
	Name   string
	About  string
	Engine Engine
}

// Presets are the engines `sully engine use` knows by name.
var Presets = []Preset{
	{PresetOllama, "Ollama on this computer (the default)", Engine{Preset: PresetOllama, BaseURL: "http://127.0.0.1:11434/v1", LocalOnly: true, ContextTokens: 8192}},
	{PresetLMStudio, "LM Studio on this computer", Engine{Preset: PresetLMStudio, BaseURL: "http://127.0.0.1:1234/v1", LocalOnly: true, ContextTokens: 8192}},
	// llama-server's default port moved from 8080 to 9931 in October 2026. Older builds still listen on
	// 8080: `sully engine use llamacpp` accepts another address, and `sully engine test` says when nothing answers.
	{PresetLlamaCpp, "llama.cpp's llama-server on this computer", Engine{Preset: PresetLlamaCpp, BaseURL: "http://127.0.0.1:9931/v1", LocalOnly: true, ContextTokens: 8192}},
	{PresetClaudeCode, "Claude Code on your Claude subscription (sends mail text to Anthropic)", Engine{Preset: PresetClaudeCode}},
	{PresetOpenAI, "OpenAI's API, with your API key (sends mail text to OpenAI)", Engine{Preset: PresetOpenAI, BaseURL: "https://api.openai.com/v1", APIKeyEnv: "OPENAI_API_KEY"}}, //nolint:gosec // the name of an environment variable, not a key
	{PresetXAI, "xAI's API, with your API key (sends mail text to xAI)", Engine{Preset: PresetXAI, BaseURL: "https://api.x.ai/v1", APIKeyEnv: "XAI_API_KEY"}},                      //nolint:gosec // the name of an environment variable, not a key
	{PresetCustom, "Any other OpenAI-compatible server: give its address", Engine{Preset: PresetCustom}},
}

// FindPreset returns the preset with that name.
func FindPreset(name string) (Preset, bool) {
	for _, p := range Presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// PresetNames lists the preset names, in the order sully shows them.
func PresetNames() []string {
	out := make([]string, 0, len(Presets))
	for _, p := range Presets {
		out = append(out, p.Name)
	}
	return out
}

// IsClaudeCode reports whether the engine is the Claude Code program rather than a server address.
func (e Engine) IsClaudeCode() bool { return e.Preset == PresetClaudeCode }

// IsLocal reports whether the engine runs on this computer, so no text leaves it.
func (e Engine) IsLocal() bool { return !e.IsClaudeCode() && IsLocalURL(e.BaseURL) }

// MayReadBodies reports whether the engine may be given the read_message tool: always when it runs on
// this computer, and otherwise only when the person turned engine.tools on.
func (e Engine) MayReadBodies() bool { return e.IsLocal() || e.Tools }

// APIKey reads the API key from the environment variable named by api_key_env. sully never saves it.
func (e Engine) APIKey() string {
	if e.APIKeyEnv == "" {
		return ""
	}
	return os.Getenv(e.APIKeyEnv)
}

// An environment variable name, the way they are conventionally written. An API key pasted here by
// mistake has lowercase letters or dashes and is refused, so it is never saved.
var envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// Validate checks the engine settings, including the local-only promise.
func (e Engine) Validate() error {
	if _, ok := FindPreset(e.Preset); !ok {
		return fmt.Errorf("engine.preset %q is not an engine sully knows: use one of %s", e.Preset, strings.Join(PresetNames(), ", "))
	}
	if e.APIKeyEnv != "" && !envName.MatchString(e.APIKeyEnv) {
		return errors.New("engine.api_key_env must be the NAME of an environment variable, like OPENAI_API_KEY, never the key itself: sully stores no secrets")
	}
	if e.ContextTokens < 0 {
		return errors.New("engine.context_tokens can't be negative")
	}
	if e.IsClaudeCode() {
		if e.LocalOnly {
			return errors.New("engine.local_only is on, but Claude Code sends mail text to Anthropic: pick an engine on this computer (sully engine use ollama) or turn engine.local_only off")
		}
		return nil
	}
	if e.BaseURL == "" {
		return errors.New("engine.base_url is empty: run `sully engine use ollama`, or another engine from `sully engine list`")
	}
	if err := checkServerURL("engine.base_url", e.BaseURL); err != nil {
		return err
	}
	if e.LocalOnly && !IsLocalURL(e.BaseURL) {
		return fmt.Errorf("engine.local_only is on, so mail text must stay on this computer, but engine.base_url is %s: use an engine on this computer or turn engine.local_only off", e.BaseURL)
	}
	return nil
}

// checkServerURL accepts https anywhere and plain http only on this computer or the home network.
func checkServerURL(key, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be a web address starting with http:// or https://, got %q", key, raw)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not contain a user name or password: sully stores no secrets", key)
	}
	if u.Scheme == "http" && !IsPrivateURL(raw) {
		return fmt.Errorf("%s %s would send mail text over the internet unencrypted: use https", key, raw)
	}
	return nil
}

// IsLocalURL reports whether a URL points at this computer (localhost or a loopback address).
func IsLocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsLoopbackAddress reports whether a numeric "host:port" address, as a dialer has it just before it
// opens a connection (after any name was looked up), is on this computer: 127.0.0.0/8 or ::1. Anything
// it cannot read as such an address is not. It is the last check behind local-only, for the chat engine
// and for the embedding client: a "localhost" that a hosts file points elsewhere still goes nowhere.
// IsLocalURL answers the same question for an address as a person writes it.
func IsLoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// IsPrivateURL reports whether a URL points at this computer or a private network address (another
// computer at home). Plain http is accepted only for these.
func IsPrivateURL(raw string) bool {
	if IsLocalURL(raw) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if strings.HasSuffix(h, ".local") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}
