#!/usr/bin/env bash
# sully detect: a read-only look at what is already on this computer. Prints one JSON object to stdout.
#
# It changes nothing: no installs, no writes, no sign-ins. The only thing it talks to is Ollama on this
# computer (127.0.0.1), to ask whether it is running and which models it has.
#
# It never looks inside a mailbox. Apple Mail and Thunderbird are found by where the app itself sits
# (or by the `thunderbird` command); ~/Library/Mail and Thunderbird profiles are never opened or listed.
#
# The sully-setup skill reads this and offers to install only what is missing.
#
# Works with bash 3.2 (macOS) and newer, and needs no jq or python. Every helper program is optional:
# when one is missing the matching value is simply empty, and the output is still valid JSON.
set -u

have() { command -v "$1" >/dev/null 2>&1; }

# json_str VALUE: print VALUE as a JSON string.
json_str() {
  local s=${1-}
  s=${s//\\/\\\\}
  s=${s//\"/\\\"}
  s=${s//$'\n'/ }
  s=${s//$'\r'/ }
  s=${s//$'\t'/ }
  s=${s//[[:cntrl:]]/}
  printf '"%s"' "$s"
}

# bool VALUE: true when VALUE is not empty.
bool() { if [ -n "${1-}" ]; then printf true; else printf false; fi; }

# tool_path NAME: where NAME is on the PATH, or nothing.
tool_path() { command -v "$1" 2>/dev/null || true; }

# first_dir PATH...: the first PATH that is a folder, or nothing. SULLY_DETECT_ROOT is put in front of
# each one; it is empty in real use and lets the tests point at a made-up folder tree.
root=${SULLY_DETECT_ROOT-}
first_dir() {
  local p
  for p in "$@"; do
    if [ -d "$root$p" ]; then
      printf '%s' "$p"
      return
    fi
  done
}
first_file() {
  local p
  for p in "$@"; do
    if [ -x "$root$p" ] && [ ! -d "$root$p" ]; then
      printf '%s' "$p"
      return
    fi
  done
}

home=${HOME-}

# --- the computer ---------------------------------------------------------------------------------------
os=$(uname -s 2>/dev/null) || os=${OSTYPE-}
case "$os" in
  Darwin* | darwin*) os=macos ;;
  Linux* | linux*) os=linux ;;
  *) os=unknown ;;
esac

arch=$(uname -m 2>/dev/null) || arch=${HOSTTYPE-}
case "$arch" in
  x86_64 | amd64) arch=x64 ;;
  aarch64 | arm64) arch=arm64 ;;
  "") arch=unknown ;;
esac

os_version=""
memory_gb=null
case "$os" in
  macos)
    os_version=$(sw_vers -productVersion 2>/dev/null) || os_version=""
    bytes=$(sysctl -n hw.memsize 2>/dev/null) || bytes=""
    case "$bytes" in
      "" | *[!0-9]*) ;;
      *) memory_gb=$(((bytes + 536870912) / 1073741824)) ;;
    esac
    ;;
  linux)
    if [ -r /etc/os-release ]; then
      # shellcheck disable=SC1091
      os_version=$(. /etc/os-release 2>/dev/null && printf '%s %s' "${ID-}" "${VERSION_ID-}") || os_version=""
    fi
    if [ -r /proc/meminfo ]; then
      while read -r key value _; do
        if [ "$key" = "MemTotal:" ]; then
          case "$value" in
            "" | *[!0-9]*) ;;
            *) memory_gb=$(((value + 524288) / 1048576)) ;;
          esac
          break
        fi
      done </proc/meminfo
    fi
    ;;
esac

# --- sully itself ---------------------------------------------------------------------------------------
sully_path=$(tool_path sully)
sully_version=""
if [ -n "$sully_path" ]; then
  out=$("$sully_path" version 2>/dev/null) || out=""
  out=${out%%$'\n'*}
  sully_version=${out#sully }
fi
config_path=${XDG_CONFIG_HOME:-$home/.config}/sully/config.toml
config_exists=false
[ -f "$config_path" ] && config_exists=true

# --- mail clients: by the app's own location only, never by looking at mail ---------------------------
apple_mail=""
thunderbird=""
case "$os" in
  macos)
    apple_mail=$(first_dir /System/Applications/Mail.app /Applications/Mail.app)
    thunderbird=$(first_dir /Applications/Thunderbird.app "$home/Applications/Thunderbird.app")
    ;;
  linux)
    thunderbird=$(tool_path thunderbird)
    if [ -z "$thunderbird" ]; then
      thunderbird=$(first_file /usr/bin/thunderbird /usr/local/bin/thunderbird /snap/bin/thunderbird \
        /var/lib/flatpak/exports/bin/org.mozilla.Thunderbird \
        "$home/.local/share/flatpak/exports/bin/org.mozilla.Thunderbird" \
        /opt/thunderbird/thunderbird /usr/lib/thunderbird/thunderbird)
    fi
    ;;
esac

# --- Homebrew ---------------------------------------------------------------------------------------------
brew_path=$(tool_path brew)

# --- local model servers -------------------------------------------------------------------------------
ollama_path=$(tool_path ollama)
ollama_running=false
ollama_version=""
ollama_models=""
if have curl; then
  reply=$(curl -s -m 2 http://127.0.0.1:11434/api/version 2>/dev/null) || reply=""
  reply=${reply//\": \"/\":\"}
  case "$reply" in
    *'"version":"'*)
      ollama_running=true
      ollama_version=${reply#*\"version\":\"}
      ollama_version=${ollama_version%%\"*}
      # Model names only. The reply is JSON; pick out each "name":"..." without needing jq.
      rest=$(curl -s -m 2 http://127.0.0.1:11434/api/tags 2>/dev/null) || rest=""
      rest=${rest//\": \"/\":\"}
      while :; do
        case "$rest" in
          *'"name":"'*) ;;
          *) break ;;
        esac
        rest=${rest#*\"name\":\"}
        name=${rest%%\"*}
        ollama_models="$ollama_models${ollama_models:+, }$(json_str "$name")"
      done
      ;;
  esac
fi

lms_path=$(tool_path lms)
if [ -z "$lms_path" ]; then
  lms_path=$(first_file "$home/.lmstudio/bin/lms")
fi
lmstudio_app=""
[ "$os" = macos ] && lmstudio_app=$(first_dir "/Applications/LM Studio.app" "$home/Applications/LM Studio.app")
llama_server_path=$(tool_path llama-server)

# --- agents, by command name ---------------------------------------------------------------------------
agent() { if have "$1"; then printf true; else printf false; fi; }

# --- skills folders ------------------------------------------------------------------------------------
# skills_dir FOLDER: {"path": ..., "exists": ...} for a folder under the home folder.
skills_dir() {
  local path=$home/$1 there=false
  [ -n "$home" ] && [ -d "$path" ] && there=true
  printf '{"path": %s, "exists": %s}' "$(json_str "$path")" "$there"
}

# --- scheduler -------------------------------------------------------------------------------------------
scheduler="none"
scheduler_available=false
watch_job=false
brief_job=false
uid=${UID-}
case "$os" in
  macos)
    scheduler=launchd
    if have launchctl; then
      scheduler_available=true
      launchctl print "gui/$uid/io.github.agentic-incubator.sully.watch" >/dev/null 2>&1 && watch_job=true
      launchctl print "gui/$uid/io.github.agentic-incubator.sully.brief" >/dev/null 2>&1 && brief_job=true
    fi
    ;;
  linux)
    scheduler=systemd
    if have systemctl && systemctl --user show-environment >/dev/null 2>&1; then
      scheduler_available=true
      [ "$(systemctl --user is-enabled sully-watch.service 2>/dev/null)" = enabled ] && watch_job=true
      [ "$(systemctl --user is-enabled sully-brief.timer 2>/dev/null)" = enabled ] && brief_job=true
    fi
    ;;
esac

# --- the answer ------------------------------------------------------------------------------------------
printf '{\n'
printf '  "os": %s,\n' "$(json_str "$os")"
printf '  "os_version": %s,\n' "$(json_str "$os_version")"
printf '  "arch": %s,\n' "$(json_str "$arch")"
printf '  "memory_gb": %s,\n' "$memory_gb"
printf '  "sully": {"present": %s, "path": %s, "version": %s, "config": %s, "config_exists": %s},\n' \
  "$(bool "$sully_path")" "$(json_str "$sully_path")" "$(json_str "$sully_version")" \
  "$(json_str "$config_path")" "$config_exists"
printf '  "mail": {\n'
printf '    "apple_mail": {"present": %s, "path": %s},\n' "$(bool "$apple_mail")" "$(json_str "$apple_mail")"
printf '    "thunderbird": {"present": %s, "path": %s}\n' "$(bool "$thunderbird")" "$(json_str "$thunderbird")"
printf '  },\n'
printf '  "homebrew": {"present": %s, "path": %s},\n' "$(bool "$brew_path")" "$(json_str "$brew_path")"
printf '  "ollama": {"present": %s, "path": %s, "running": %s, "version": %s, "models": [%s]},\n' \
  "$(bool "$ollama_path")" "$(json_str "$ollama_path")" "$ollama_running" "$(json_str "$ollama_version")" \
  "$ollama_models"
printf '  "lmstudio": {"cli": %s, "cli_path": %s, "app": %s},\n' \
  "$(bool "$lms_path")" "$(json_str "$lms_path")" "$(bool "$lmstudio_app")"
printf '  "llama_cpp": {"present": %s, "path": %s},\n' "$(bool "$llama_server_path")" "$(json_str "$llama_server_path")"
printf '  "agents": {"claude": %s, "codex": %s, "opencode": %s, "grok": %s, "antigravity": %s, "hermes": %s},\n' \
  "$(agent claude)" "$(agent codex)" "$(agent opencode)" "$(agent grok)" "$(agent antigravity)" "$(agent hermes)"
printf '  "skills_dirs": {\n'
printf '    "claude": %s,\n' "$(skills_dir .claude/skills)"
printf '    "agents": %s,\n' "$(skills_dir .agents/skills)"
printf '    "antigravity": %s,\n' "$(skills_dir .gemini/config/skills)"
printf '    "hermes": %s,\n' "$(skills_dir .hermes/skills)"
printf '    "opencode": %s,\n' "$(skills_dir .config/opencode/skills)"
printf '    "grok": %s\n' "$(skills_dir .grok/skills)"
printf '  },\n'
printf '  "scheduler": {"kind": %s, "available": %s, "watch_installed": %s, "brief_installed": %s}\n' \
  "$(json_str "$scheduler")" "$scheduler_available" "$watch_job" "$brief_job"
printf '}\n'
