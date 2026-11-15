# shellcheck shell=bash
# Read KEY=VALUE lines from a file without evaluating them as shell code.
# Usage (sourced): envfile_get FILE KEY  -> prints the value (empty if missing)

envfile_get() {
    local file="$1" key="$2" line
    while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in
            "$key="*) printf '%s' "${line#*=}"; return 0 ;;
        esac
    done < "$file"
}
