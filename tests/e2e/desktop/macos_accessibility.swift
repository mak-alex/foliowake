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
guard CommandLine.arguments.count == 5, let pid = Int32(CommandLine.arguments[1]) else {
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

if CommandLine.arguments[4] == "pdf" {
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
