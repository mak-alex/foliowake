import ApplicationServices
import Foundation

func fail(_ message: String, code: Int32 = 1) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(code)
}

guard AXIsProcessTrusted() else {
    fail("SKIP native macOS: инструменту AX недоступен интерфейс специальных возможностей.", code: 77)
}
if CommandLine.arguments == [CommandLine.arguments[0], "--check"] {
    exit(0)
}
guard (5...6).contains(CommandLine.arguments.count), let pid = Int32(CommandLine.arguments[1]) else {
    fail("Ожидались PID, название книги, проверяемый текст и формат.")
}

func attribute(_ element: AXUIElement, _ name: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else {
        return nil
    }
    return value
}

let app = AXUIElementCreateApplication(pid)
AXUIElementSetMessagingTimeout(app, 2)

func find(_ caption: String, role: String? = nil) -> AXUIElement {
    let deadline = Date().addingTimeInterval(12)
    while Date() < deadline {
        var pending = [app]
        for _ in 0..<2500 {
            guard let element = pending.popLast() else { break }
            let actualRole = attribute(element, kAXRoleAttribute) as? String
            if role == nil || actualRole == role {
                let texts = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute]
                    .compactMap { attribute(element, $0) as? String }
                if texts.contains(where: { $0.contains(caption) }) {
                    return element
                }
            }
            if let children = attribute(element, kAXChildrenAttribute) as? [AXUIElement] {
                pending.append(contentsOf: children.reversed())
            }
        }
        Thread.sleep(forTimeInterval: 0.15)
    }
    fail("AX: не найден элемент «\(caption)».")
}

func click(_ caption: String) {
    let button = find(caption, role: kAXButtonRole)
    guard AXUIElementPerformAction(button, kAXPressAction as CFString) == .success else {
        fail("AX: не удалось нажать «\(caption)».")
    }
}

let mode = CommandLine.arguments[4]
let bookTitle = CommandLine.arguments[2]
let bookText = CommandLine.arguments[3]
if mode == "locale" {
    guard CommandLine.arguments.count == 6 else { fail("Expected locale test parameters.") }
    let parameters = CommandLine.arguments[5].split(separator: ",", omittingEmptySubsequences: false).map(String.init)
    guard parameters.count == 3 else { fail("Invalid locale test parameters.") }
    let language = parameters[0] == "system"
        ? Locale.preferredLanguages.compactMap { $0.lowercased().split(whereSeparator: { $0 == "-" || $0 == "_" }).first.map(String.init) }.first { ["en", "ru", "kk"].contains($0) } ?? "ru"
        : parameters[0]
    let target = parameters[1]
    let labels = [
        "en": ["Library", "Reading", "Back to library", "Filters and navigation", "Settings", "Interface language", "Save settings"],
        "ru": ["Библиотека", "Чтение", "Вернуться в библиотеку", "Фильтры и навигация", "Настройки", "Язык интерфейса", "Сохранить настройки"],
        "kk": ["Кітапхана", "Оқу", "Кітапханаға оралу", "Сүзгілер мен навигация", "Баптаулар", "Интерфейс тілі", "Баптауларды сақтау"],
    ]
    guard let current = labels[language] else { fail("Unknown test locale.") }
    if parameters[2] == "1" {
        _ = find("Foliowake — " + current[0], role: kAXWindowRole)
        let book = find(bookTitle, role: kAXRowRole)
        guard AXUIElementSetAttributeValue(book, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
            fail("Could not focus the test book.")
        }
        for keyDown in [true, false] {
            guard let event = CGEvent(keyboardEventSource: nil, virtualKey: 36, keyDown: keyDown) else {
                fail("Could not send Return.")
            }
            event.postToPid(pid)
        }
    }
    _ = find("Foliowake — " + current[1], role: kAXWindowRole)
    _ = find(bookText)
    if !target.isEmpty {
        guard let next = labels[target], let choice = ["en": "English", "ru": "Русский", "kk": "Қазақша"][target] else {
            fail("Unknown target locale.")
        }
        click(current[2])
        _ = find("Foliowake — " + current[0], role: kAXWindowRole)
        click("Foliowake · " + current[3])
        click(current[4])
        let system = ["en": "System language", "ru": "Как в системе", "kk": "Жүйе тілі"][language]!
        let options = [system, "English", "Русский", "Қазақша"]
        let down: CGKeyCode = 125, up: CGKeyCode = 126, enter: CGKeyCode = 36
        // A delayed native popup can miss an arrow event. Re-read the value before retrying.
        for _ in 0..<3 {
            let picker = find(current[5], role: kAXPopUpButtonRole)
            guard let value = attribute(picker, kAXValueAttribute) as? String,
                  let selected = options.firstIndex(of: value), let desired = options.firstIndex(of: choice) else {
                fail("Cannot determine the selected language.")
            }
            if selected == desired { break }
            guard AXUIElementSetAttributeValue(picker, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success,
                  AXUIElementPerformAction(picker, kAXPressAction as CFString) == .success else {
                fail("Could not focus and open the language picker.")
            }
            Thread.sleep(forTimeInterval: 0.3)
            let offset = desired - selected
            for key in Array(repeating: offset > 0 ? down : up, count: abs(offset)) + [enter] {
                for pressed in [true, false] {
                    guard let event = CGEvent(keyboardEventSource: nil, virtualKey: key, keyDown: pressed) else {
                        fail("Could not send a language selection key.")
                    }
                    event.postToPid(pid)
                }
                Thread.sleep(forTimeInterval: 0.2)
            }
            Thread.sleep(forTimeInterval: 0.3)
        }
        let picker = find(current[5], role: kAXPopUpButtonRole)
        guard (attribute(picker, kAXValueAttribute) as? String) == choice else {
            fail("Language picker did not select \(choice): \(attribute(picker, kAXValueAttribute) as? String ?? "unavailable")")
        }
        click(current[6])
        _ = find(next[5], role: kAXPopUpButtonRole)
    }
    print("Native macOS locale: \(language) reading, target: \(target)")
    exit(0)
}
if mode == "sync-pdf" {
    _ = find("Foliowake — Чтение", role: kAXWindowRole)
    _ = find("Страница 2 / 2")
    _ = find("Страница 2", role: kAXImageRole)
    click("Предыдущая")
    _ = find("Страница 1 / 2")
    exit(0)
}
if mode == "crash-preview" {
    _ = find("Foliowake — Библиотека", role: kAXWindowRole)
    click("Foliowake · Фильтры и навигация")
    click("Сообщить о сбое")
    let diagnostics = find(bookText, role: kAXTextAreaRole)
    guard let preview = attribute(diagnostics, kAXValueAttribute) as? String,
          preview.contains(bookText), preview.contains("macOS · arm64"),
          !preview.contains("PRIVATE-TEST-PATH"),
          !preview.contains("synthetic-opaque-panic-message") else {
        fail("AX: неверный локальный предпросмотр отчёта.")
    }
    _ = find("Открыть черновик на GitHub", role: "AXLink")
    click("Закрыть")
    exit(0)
}
if mode == "opds-search" {
    guard CommandLine.arguments.count == 6 else {
        fail("Ожидался поисковый запрос для OPDS.")
    }
    _ = find("Foliowake — Библиотека", role: kAXWindowRole)
    let field = find("Название, автор или серия", role: kAXTextFieldRole)
    guard AXUIElementSetAttributeValue(field, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
        fail("AX: не удалось сфокусировать поиск по каталогу.")
    }
    let search = Array(CommandLine.arguments[5].utf16)
    guard let keyDown = CGEvent(keyboardEventSource: nil, virtualKey: 0, keyDown: true),
          let keyUp = CGEvent(keyboardEventSource: nil, virtualKey: 0, keyDown: false) else {
        fail("AX: не удалось создать событие ввода для поиска.")
    }
    keyDown.keyboardSetUnicodeString(stringLength: search.count, unicodeString: search)
    keyUp.keyboardSetUnicodeString(stringLength: search.count, unicodeString: search)
    keyDown.postToPid(pid)
    keyUp.postToPid(pid)
    _ = find("Найдено в OPDS")
    _ = find(bookTitle)
    click("Скачать TXT")
    _ = find("Предпросмотр книги")
    click("Читать")
    _ = find("Foliowake — Чтение", role: kAXWindowRole)
    _ = find(bookText)
} else if mode == "opds-offline" {
    _ = find("Foliowake — Чтение", role: kAXWindowRole)
    _ = find(bookTitle)
    _ = find(bookText)
    exit(0)
} else if mode == "pdf" {
    _ = find("Foliowake — Чтение", role: kAXWindowRole)
    _ = find("Страница 2 / 2")
    _ = find("Страница 2", role: kAXImageRole)
} else {
    _ = find("Foliowake — Библиотека", role: kAXWindowRole)
    let book = find(CommandLine.arguments[2], role: kAXRowRole)
    guard AXUIElementSetAttributeValue(book, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
        fail("AX: не удалось сфокусировать строку книги.")
    }
    let returnKey: CGKeyCode = 36
    for keyDown in [true, false] {
        guard let event = CGEvent(keyboardEventSource: nil, virtualKey: returnKey, keyDown: keyDown) else {
            fail("AX: не удалось создать событие клавиши Return.")
        }
        event.postToPid(pid)
    }
    _ = find("Foliowake — Чтение", role: kAXWindowRole)
    _ = find(CommandLine.arguments[3])
}
click("Поставить закладку")
_ = find("Закладка добавлена")
