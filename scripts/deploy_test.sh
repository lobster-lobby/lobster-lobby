#!/bin/bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY_SCRIPT="$SCRIPT_DIR/deploy.sh"

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

# Synthesize a 32-byte test value at runtime (avoids secret-shaped literals)
valid_secret="$(printf '%032d' 0)"

run_preflight() {
    env -i PATH="$PATH" HOME="$tmp_dir/home" "$@" bash "$DEPLOY_SCRIPT" --preflight-only
}

# 1. export KEY=value syntax (spaces, tabs, single/double quotes) is accepted
mkdir -p "$tmp_dir/export_ok"
cat > "$tmp_dir/export_ok/.env" <<EOF
  export ENV=production
export   JWT_SECRET="$valid_secret"
export	CORS_ORIGINS='https://example.org'
EOF

if ! run_preflight DEPLOY_DIR="$tmp_dir/export_ok" >/dev/null 2>&1; then
    echo "FAIL: expected export KEY=value syntax to pass preflight" >&2
    exit 1
fi

# 2. Splitting required keys across two .env files must fail (never merge a fallback file)
mkdir -p "$tmp_dir/split_deploy" "$tmp_dir/split_repo/backend"
cat > "$tmp_dir/split_deploy/.env" <<EOF
ENV=production
CORS_ORIGINS=https://example.org
EOF
cat > "$tmp_dir/split_repo/backend/.env" <<EOF
JWT_SECRET=$valid_secret
EOF

if run_preflight DEPLOY_DIR="$tmp_dir/split_deploy" REPO_DIR="$tmp_dir/split_repo" >/dev/null 2>&1; then
    echo "FAIL: expected split .env files to fail preflight" >&2
    exit 1
fi

# 3. Explicit ENV_FILE override checks only that file
if ! run_preflight ENV_FILE="$tmp_dir/export_ok/.env" DEPLOY_DIR="$tmp_dir/split_deploy" >/dev/null 2>&1; then
    echo "FAIL: expected explicit ENV_FILE override to pass preflight" >&2
    exit 1
fi

# 4. Inherited shell variables must not mask missing keys in .env
if run_preflight DEPLOY_DIR="$tmp_dir/split_deploy" JWT_SECRET="$valid_secret" >/dev/null 2>&1; then
    echo "FAIL: expected inherited JWT_SECRET not to mask missing key in .env" >&2
    exit 1
fi

warning=$(run_preflight DEPLOY_DIR="$tmp_dir/export_ok" TRUSTED_PROXIES=ignored 2>&1)
[[ "$warning" == *"TRUSTED_PROXIES is empty"* ]] || exit 1
echo 'TRUSTED_PROXIES=192.0.2.1' >> "$tmp_dir/export_ok/.env"
configured=$(run_preflight DEPLOY_DIR="$tmp_dir/export_ok" 2>&1)
[[ "$configured" != *"TRUSTED_PROXIES is empty"* ]] || exit 1

echo "PASS: scripts/deploy.sh preflight tests"
