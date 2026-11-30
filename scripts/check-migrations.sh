#!/usr/bin/env bash
# Fail on destructive DDL in forward migrations unless a reviewer annotated it.
# Down migrations are expected to drop objects and are not scanned.
set -uo pipefail

PATTERN='(^|[^[:alnum:]_])(DROP[[:space:]]+(TABLE|COLUMN|INDEX|SCHEMA|DATABASE)|TRUNCATE|DELETE[[:space:]]+FROM)([^[:alnum:]_]|$)'
REVOKE='^[[:space:]]*REVOKE[[:space:]]+[^;]+;?[[:space:]]*$'
TRUNCATE_TRIGGER='^[[:space:]]*(CREATE[[:space:]]+TRIGGER[[:space:]]+[^;]+[[:space:]]+)?(BEFORE|AFTER)[[:space:]]+TRUNCATE[[:space:]]+ON[[:space:]]+[^;]+;?[[:space:]]*$'
RAISE_EXCEPTION="^[[:space:]]*RAISE[[:space:]]+EXCEPTION[[:space:]]+'([^']|'')*';?[[:space:]]*$"
shopt -s nocasematch

scan_dirs() {
  local found=0
  local file line text
  while IFS= read -r -d '' file; do
    while IFS= read -r line; do
      text="${line#*:}"
      [[ "$text" == *"-- safe:"* ]] && continue
      [[ "$text" =~ ^[[:space:]]*-- ]] && continue
      # The exception applies to a complete line with a single protective statement.
      [[ "$text" =~ $REVOKE || "$text" =~ $TRUNCATE_TRIGGER || "$text" =~ $RAISE_EXCEPTION ]] && continue
      printf '%s\n' "$line"
      found=1
    done < <(grep -nEi "$PATTERN" "$file" || true)
  done < <(find "$@" -type f -name '*.up.sql' -print0 2>/dev/null || true)
  return "$found"
}

if [[ "${1:-}" == "--self-test" ]]; then
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  printf 'CREATE TABLE a (id int);\n' > "$tmp/good.up.sql"
  printf '%s\n' \
    'CREATE TRIGGER reject_truncate BEFORE TRUNCATE ON a EXECUTE FUNCTION reject_mutation();' \
    '  BEFORE TRUNCATE ON a' \
    'ReVoKe TRUNCATE ON a FROM app;' \
    "RAISE EXCEPTION 'Cannot TRUNCATE a';" >> "$tmp/good.up.sql"
  if ! scan_dirs "$tmp"; then
    echo "self-test failed: additive migration was rejected" >&2
    exit 1
  fi
  for statement in \
    'DROP TABLE a;' \
    'DROP TABLE reject_legacy;' \
    'REVOKE TRUNCATE ON a FROM app; DROP TABLE a;' \
    "RAISE EXCEPTION 'Cannot TRUNCATE a'; DELETE FROM a;"; do
    printf '%s\n' "$statement" > "$tmp/bad.up.sql"
    if scan_dirs "$tmp"; then
      echo "self-test failed: destructive migration was accepted" >&2
      exit 1
    fi
  done
  printf 'DROP TABLE a; -- safe: rebuilt in 0002\n' > "$tmp/bad.up.sql"
  if ! scan_dirs "$tmp"; then
    echo "self-test failed: annotated migration was rejected" >&2
    exit 1
  fi
  echo "check-migrations self-test passed"
  exit 0
fi

dirs=("$@")
if [[ ${#dirs[@]} -eq 0 ]]; then dirs=("."); fi
if scan_dirs "${dirs[@]}"; then
  echo "check-migrations: no unreviewed destructive DDL"
else
  echo "Unreviewed destructive DDL in forward migrations. Add '-- safe: <reason>' or move it to a down migration." >&2
  exit 1
fi
