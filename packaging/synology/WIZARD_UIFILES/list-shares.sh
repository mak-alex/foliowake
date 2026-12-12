#!/bin/sh
# Перечисляет доступные общие папки без обхода содержимого.
for volume in /volume[1-9]*; do
    [ -d "$volume" ] && [ ! -L "$volume" ] || continue
    case "${volume#/volume}" in ''|*[!0-9]*) continue ;; esac
    for folder in "$volume"/*; do
        [ -d "$folder" ] && [ ! -L "$folder" ] && [ -r "$folder" ] && [ -x "$folder" ] || continue
        case "${folder##*/}" in @*|.*) continue ;; esac
        case "$folder" in
            *'"'*|*'\'*|*'
'*) continue ;;
        esac
        printf '%s\n' "$folder"
    done
done
