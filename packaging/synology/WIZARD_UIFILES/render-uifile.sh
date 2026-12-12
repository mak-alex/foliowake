#!/bin/sh
set -eu
umask 077

template="$(dirname "$0")/wizard-template"
output=${SYNOPKG_TEMP_LOGFILE:?}

# Список формируется только с правами пакета и передаётся непосредственно мастеру DSM.
list_paths="$(cat "$(dirname "$0")/list-shares.sh")"
choices=''
package_uid="$(id -u Foliowake 2>/dev/null || true)"
if [ -n "$package_uid" ] && [ "$package_uid" != 0 ]; then
    if [ "$(id -u)" = "$package_uid" ]; then
        choices="$(sh -c "$list_paths" 2>/dev/null || true)"
    elif [ "$(id -u)" = 0 ] && command -v sudo >/dev/null 2>&1; then
        choices="$(sudo -n -u Foliowake -- /bin/sh -c "$list_paths" 2>/dev/null || true)"
    fi
fi

if [ -z "$choices" ]; then
    cat "$template" > "$output"
    exit 0
fi

printf '%s\n' "$choices" | LC_ALL=C awk '
    BEGIN { options = "[[\"Выберите папку\",\"\"]]" }
    /^\/volume/ && !/[[:cntrl:]]/ && ++count <= 64 {
        options = substr(options, 1, length(options) - 1) ",[\"" $0 "\",\"" $0 "\"]]"
    }
    END {
        if (!count) {
            while ((getline line < ARGV[1]) > 0) print line
            exit
        }
        while ((getline line < ARGV[1]) > 0) {
            if (line ~ /"step_title": "Папки с книгами"/) {
                print line
                getline line < ARGV[1]
                print line
                for (i = 1; i <= 2; i++) {
                    print "      {"
                    print "        \"type\": \"combobox\","
                    print "        \"subitems\": [{\"key\":\"foliowake_share_" i "\",\"desc\":\"Общая папка " i "\",\"defaultValue\":\"\","
                    print "          \"editable\":false,\"forceSelection\":true,\"mode\":\"local\",\"displayField\":\"label\",\"valueField\":\"path\","
                    print "          \"store\":{\"xtype\":\"arraystore\",\"fields\":[\"label\",\"path\"],\"data\":" options "}}]"
                    print "      },"
                }
                continue
            }
            print line
        }
    }
' "$template" - > "$output"
