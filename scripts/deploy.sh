#!/bin/bash
set -euo pipefail

REPO_DIR="${REPO_DIR:-$HOME/clawd/vault/dev/repos/lobster-lobby}"
DEPLOY_DIR="${DEPLOY_DIR:-$HOME/lobster-lobby}"

load_env_file_defaults() {
    local env_file="$1"
    [ -f "$env_file" ] || return 0
    while IFS= read -r line || [ -n "$line" ]; do
        # Strip trailing CR, leading whitespace, and ignore comments/blank lines
        line="${line%$'\r'}"
        line="${line#"${line%%[![:space:]]*}"}"
        [[ -z "$line" || "$line" == \#* ]] && continue
        # Strip optional leading "export " prefix (matching godotenv)
        if [[ "$line" =~ ^export[[:space:]]+(.*) ]]; then
            line="${BASH_REMATCH[1]}"
        fi
        [[ "$line" == *=* ]] || continue
        local key="${line%%=*}"
        local val="${line#*=}"
        key="${key%"${key##*[![:space:]]}"}"
        val="${val#"${val%%[![:space:]]*}"}"
        val="${val%"${val##*[![:space:]]}"}"
        # Strip surrounding single or double quotes if present
        if [[ "$val" == \"*\" && "$val" == *\" && ${#val} -ge 2 ]]; then
            val="${val:1:${#val}-2}"
        elif [[ "$val" == \'*\' && "$val" == *\' && ${#val} -ge 2 ]]; then
            val="${val:1:${#val}-2}"
        fi
        case "$key" in
            ENV|JWT_SECRET|CORS_ORIGINS|TRUSTED_PROXIES)
                if [ -z "${!key:-}" ]; then
                    printf -v "$key" '%s' "$val"
                fi
                ;;
        esac
    done < "$env_file"
}

preflight_env_check() {
    # Clear inherited shell variables so an operator's exported environment
    # cannot mask a missing key in the service's .env file.
    local ENV=""
    local JWT_SECRET=""
    local CORS_ORIGINS=""
    local TRUSTED_PROXIES=""

    # Match backend/cmd/server/main.go (godotenv.Load() loads only .env from the working directory)
    local env_file="${ENV_FILE:-$DEPLOY_DIR/.env}"
    load_env_file_defaults "$env_file"

    local errors=0
    local env_val="${ENV:-}"
    env_val="${env_val#"${env_val%%[![:space:]]*}"}"
    env_val="${env_val%"${env_val##*[![:space:]]}"}"

    case "$env_val" in
        development|staging|production|test) ;;
        "")
            echo "❌ Preflight failed: ENV must be set (allowed: development, staging, production, test)" >&2
            errors=1
            ;;
        *)
            echo "❌ Preflight failed: invalid ENV '$env_val' (allowed: development, staging, production, test)" >&2
            errors=1
            ;;
    esac

    local jwt_len
    jwt_len=$(LC_ALL=C printf '%s' "${JWT_SECRET:-}" | wc -c)
    if [ "$jwt_len" -lt 32 ]; then
        echo "❌ Preflight failed: JWT_SECRET must be set and at least 32 bytes long (got $jwt_len bytes)" >&2
        errors=1
    fi

    if [ "$env_val" != "development" ] && [ "$env_val" != "test" ]; then
        if [ -z "${TRUSTED_PROXIES//[[:space:],]/}" ]; then
            echo "Warning: TRUSTED_PROXIES is empty. Behind a reverse proxy, visitors share the proxy's request limits." >&2
        fi
        local cors_cleaned="${CORS_ORIGINS:-}"
        cors_cleaned="${cors_cleaned//,/}"
        cors_cleaned="${cors_cleaned//[[:space:]]/}"
        if [ -z "$cors_cleaned" ]; then
            echo "❌ Preflight failed: CORS_ORIGINS must be set when ENV is '$env_val'" >&2
            errors=1
        fi
    fi

    if [ "$errors" -ne 0 ]; then
        echo "Aborting deploy before rebuild or service restart." >&2
        return 1
    fi
}

echo "=== Lobster Lobby Deploy ==="

# Validate required runtime configuration before rebuilding or restarting
preflight_env_check
if [ "${1:-}" = "--preflight-only" ]; then
    echo "✅ Preflight checks passed."
    exit 0
fi

# Pull latest
cd "$REPO_DIR"
git pull origin main

# Build frontend
echo "Building frontend..."
cd "$REPO_DIR/frontend"
npm run build
rm -rf "$DEPLOY_DIR/frontend/dist"
mkdir -p "$DEPLOY_DIR/frontend/dist"
cp -r dist/* "$DEPLOY_DIR/frontend/dist/"

# Build backend
echo "Building backend..."
cd "$REPO_DIR/backend"
go build -o "$DEPLOY_DIR/backend" ./cmd/server

# Restart service
echo "Restarting service..."
systemctl --user restart lobster-lobby-api.service
sleep 2

# Health check
STATUS=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:8090/api/policies)
if [ "$STATUS" = "200" ]; then
    echo "✅ Deploy successful! API health check passed."
else
    echo "❌ Deploy failed! API returned $STATUS"
    exit 1
fi
