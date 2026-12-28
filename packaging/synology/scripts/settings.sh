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

# DSM передаёт ответы через окружение. Удаляем их до запуска дочерних процессов.
read_admin_fields() {
    unset admin_secret admin_repeat
    admin_secret=${foliowake_lan_admin_password:-}
    admin_repeat=${foliowake_lan_admin_confirm:-}
    unset foliowake_lan_admin_password foliowake_lan_admin_confirm
}

validate_admin() {
    admin_mode=${foliowake_lan_admin:-}
    saved="${SYNOPKG_PKGVAR:-/var/packages/Foliowake/var}"
    case "$admin_mode" in
        ''|on|off) ;;
        *) report_error 'Выберите режим доступа admin из списка.'; return 1 ;;
    esac
    if [ "$admin_secret" != "$admin_repeat" ]; then
        report_error 'Пароли admin не совпадают.'
        return 1
    fi
    if [ "${foliowake_lan_web:-}" = off ]; then
        if [ "$admin_mode" = on ]; then
            report_error 'Для доступа admin разрешите веб-читалку по HTTP.'
            return 1
        fi
        admin_mode=off
    fi
    if [ -z "$admin_mode" ] && [ -f "$saved/lan-admin.hash" ]; then
        admin_mode=on
    fi
    if [ "$admin_mode" != on ]; then
        if [ -n "$admin_secret" ]; then
            report_error 'Чтобы задать пароль, включите доступ admin.'
            return 1
        fi
        return 0
    fi
    if [ "${foliowake_lan_web:-}" != on ] && [ ! -f "$saved/lan-web" ]; then
        report_error 'Для доступа admin разрешите веб-читалку по HTTP.'
        return 1
    fi
    if [ -L "$saved/lan-admin.hash" ] ||
       { [ -e "$saved/lan-admin.hash" ] && [ ! -f "$saved/lan-admin.hash" ]; }; then
        report_error 'Настройка admin должна быть обычным файлом внутри каталога пакета.'
        return 1
    fi
    if [ -z "$admin_secret" ]; then
        if [ ! -s "$saved/lan-admin.hash" ]; then
            report_error 'При первом включении задайте отдельный пароль admin.'
            return 1
        fi
        return 0
    fi
    # До распаковки новой версии нельзя вызвать lan-admin-password. Проверяем
    # UTF-8 в байтовой локали, включая TrimSpace и IsControl как в Go.
    if ! printf '%s\n' "$admin_secret" | LC_ALL=C awk '
        function space(c) {
            return c == 32 || c == 160 || c == 5760 || (c >= 8192 && c <= 8202) ||
                   c == 8232 || c == 8233 || c == 8239 || c == 8287 || c == 12288
        }
        BEGIN { for (i = 1; i < 256; ++i) byte[sprintf("%c", i)] = i }
        NR != 1 || length > 512 { exit 1 }
        {
            for (i = 1; i <= length; ) {
                b = byte[substr($0, i++, 1)]
                if (b < 128)      { c = b;       rest = 0; minimum = 0 }
                else if (b < 194) { exit 1 }
                else if (b < 224) { c = b - 192; rest = 1; minimum = 128 }
                else if (b < 240) { c = b - 224; rest = 2; minimum = 2048 }
                else if (b < 245) { c = b - 240; rest = 3; minimum = 65536 }
                else { exit 1 }
                while (rest-- > 0) {
                    b = byte[substr($0, i++, 1)]
                    if (b < 128 || b >= 192) exit 1
                    c = c * 64 + b - 128
                }
                if (c < minimum || (c >= 55296 && c <= 57343) || c > 1114111 ||
                    c < 32 || (c >= 127 && c < 160)) exit 1
                ++count
                if ((count == 1 || i > length) && space(c)) exit 1
            }
            if (count < 12 || count > 128) exit 1
        }
    '; then
        report_error 'Укажите 12–128 символов без управляющих знаков и пробелов по краям.'
        return 1
    fi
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
    validate_admin || return 1
    if ! valid_web_host "${foliowake_web_host:-}"; then
        report_error 'Введите DNS-имя браузерного HTTPS без схемы и порта, например library.example.net.'
        return 1
    fi
    if ! folders="$(selected_folders)" || ! printf '%s\n' "$folders" | normalized_folders >/dev/null; then
        report_error 'Укажите пути к существующим папкам на NAS, например /volume3/Books. Дополнительные пути разделяйте точкой с запятой.'
        return 1
    fi
}
