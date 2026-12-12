#!/bin/sh
# Валидирует значения мастера, не меняя права доступа к общим папкам.

report_error() {
    if [ -n "${SYNOPKG_TEMP_LOGFILE:-}" ]; then
        printf '%s\n' "$1" > "$SYNOPKG_TEMP_LOGFILE"
    else
        printf '%s\n' "$1" >&2
    fi
}

valid_bind() {
    [ -z "$1" ] || printf '%s\n' "$1" | awk -F '[.]' '
        NR > 1 { exit 1 }
        NF != 4 { exit 1 }
        {
            for (i = 1; i <= 4; i++)
                if ($i !~ /^(0|[1-9][0-9]*)$/ || length($i) > 3 || $i + 0 > 255) exit 1
            if (!($1 == 10 || ($1 == 192 && $2 == 168) || ($1 == 172 && $2 >= 16 && $2 <= 31))) exit 1
        }
    '
}

valid_web_host() {
    [ -z "$1" ] || printf '%s\n' "$1" | awk -F '[.]' '
        NR != 1 || NF < 2 || length($0) > 253 { exit 1 }
        {
            for (i = 1; i <= NF; i++)
                if ($i !~ /^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$/ || length($i) > 63) exit 1
            if ($NF !~ /[A-Za-z]/) exit 1
        }
    '
}

selected_folders() {
    # Перевод строки является разделителем постоянного файла.
    for input in "${foliowake_share_1:-}" "${foliowake_share_2:-}" "${foliowake_extra_folders:-}"; do
        case "$input" in *'
'*) return 1 ;; esac
    done
    printf '%s\n' "${foliowake_share_1:-}" "${foliowake_share_2:-}"
    printf '%s\n' "${foliowake_extra_folders:-}" | tr ';' '\n'
}

normalized_folders() {
    awk '
        $0 ~ /[[:cntrl:]]/ { exit 1 }
        {
            sub(/^ +/, "")
            sub(/ +$/, "")
            sub(/\/+$/, "")
        }
        $0 == "" { next }
        $0 !~ /^\/volume[1-9][0-9]*\/[^@.\/][^\/]*(\/[^\/]+)*$/ ||
          $0 ~ /\/\.\.?($|\/)/ || $0 ~ /\/\// { exit 1 }
        !seen[$0]++ { print }
    '
}

validate_settings() {
    if ! valid_bind "${foliowake_bind:-}"; then
        report_error 'Укажите частный IPv4-адрес NAS (например, 192.168.1.10) или оставьте поле пустым.'
        return 1
    fi
    case "${foliowake_lan_web:-}" in
        ''|off) ;;
        on)
            reader_bind=${foliowake_bind:-}
            if [ -z "$reader_bind" ] && [ -n "${SYNOPKG_PKGVAR:-}" ] && [ -r "$SYNOPKG_PKGVAR/bind" ]; then
                reader_bind="$(cat "$SYNOPKG_PKGVAR/bind")"
            fi
            if [ -z "$reader_bind" ] || ! valid_bind "$reader_bind"; then
                report_error 'Для локальной веб-читалки укажите частный IPv4-адрес NAS.'
                return 1
            fi
            ;;
        *)
            report_error 'Выберите режим веб-читалки из списка.'
            return 1
            ;;
    esac
    if ! valid_web_host "${foliowake_web_host:-}"; then
        report_error 'Введите DNS-имя браузерного HTTPS без схемы и порта, например library.example.net.'
        return 1
    fi
    if ! folders="$(selected_folders)" || ! printf '%s\n' "$folders" | normalized_folders >/dev/null; then
        report_error 'Укажите пути к существующим папкам на NAS, например /volume3/Books. Дополнительные пути разделяйте точкой с запятой.'
        return 1
    fi
}
