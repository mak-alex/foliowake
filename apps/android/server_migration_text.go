package main

import (
	"errors"
	"net/http"
)

type migrationText struct {
	title, description, address, submit                 string
	checking, opening, importing                        string
	noConnection, invalidAddress, sameAddress, httpPort string
	missingKey, changedKey, ownerProof, wrongProfile    string
	unavailable, openFailed, switchFailed               string
}

func serverMigrationText(language androidLanguage) migrationText {
	switch language {
	case "en":
		return migrationText{
			title:          "Change address",
			description:    "Enter the new local HTTPS address of the same library. Your books on this device and pending changes will be kept.",
			address:        "New HTTPS address",
			submit:         "Move connection",
			checking:       "Checking your existing profile at the new address…",
			opening:        "Opening the library…",
			importing:      "Wait for the book import to finish.",
			noConnection:   "Connect to your library first.",
			invalidAddress: "Enter only a local HTTPS address with a private IPv4 address, such as https://192.168.1.12:7411.",
			sameAddress:    "This address is already in use.",
			httpPort:       "This port serves HTTP. Use the HTTPS address from your server settings.",
			missingKey:     "The previous connection has no verified server key.",
			changedKey:     "The server key differs from the saved key. Check the address and the server.",
			ownerProof:     "The new server could not verify the previous owner's access key.",
			wrongProfile:   "The new server could not verify your existing profile.",
			unavailable:    "Could not verify the new address. Check the server address and your local network connection.",
			openFailed:     "Could not open your local library. Check the free space on this device.",
			switchFailed:   "Could not switch libraries. Check the free space on this device.",
		}
	case "kk":
		return migrationText{
			title:          "Мекенжайды өзгерту",
			description:    "Сол кітапхананың жаңа жергілікті HTTPS мекенжайын енгізіңіз. Құрылғыдағы кітаптар мен синхрондау кезегі сақталады.",
			address:        "Жаңа HTTPS мекенжайы",
			submit:         "Байланысты көшіру",
			checking:       "Бұрынғы профиль жаңа мекенжай бойынша тексеріліп жатыр…",
			opening:        "Кітапхана ашылып жатыр…",
			importing:      "Кітаптарды импорттау аяқталғанша күтіңіз.",
			noConnection:   "Алдымен кітапханаңызға қосылыңыз.",
			invalidAddress: "Жеке IPv4 мекенжайы бар жергілікті HTTPS мекенжайын ғана енгізіңіз. Мысалы, https://192.168.1.12:7411.",
			sameAddress:    "Бұл мекенжай қолданыста.",
			httpPort:       "Бұл порт HTTP арқылы жауап береді. Сервер баптауларындағы HTTPS мекенжайын пайдаланыңыз.",
			missingKey:     "Бұрынғы байланыста сервердің расталған кілті жоқ.",
			changedKey:     "Сервер кілті сақталған кілтке сәйкес келмейді. Мекенжай мен серверді тексеріңіз.",
			ownerProof:     "Жаңа сервер иесінің бұрынғы кіру кілтін растай алмады.",
			wrongProfile:   "Жаңа сервер бұрынғы профиліңізді растай алмады.",
			unavailable:    "Жаңа мекенжайды тексеру мүмкін болмады. Сервер мекенжайын және жергілікті желіге қосылымды тексеріңіз.",
			openFailed:     "Жергілікті кітапхананы ашу мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз.",
			switchFailed:   "Кітапхананы ауыстыру мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз.",
		}
	default:
		return migrationText{
			title:          "Сменить адрес",
			description:    "Укажите новый локальный HTTPS-адрес той же библиотеки. Книги на устройстве и очередь синхронизации сохранятся.",
			address:        "Новый HTTPS-адрес",
			submit:         "Перенести подключение",
			checking:       "Проверяем прежний профиль по новому адресу…",
			opening:        "Открываем библиотеку…",
			importing:      "Дождитесь завершения импорта книг.",
			noConnection:   "Сначала подключитесь к своей библиотеке.",
			invalidAddress: "Введите только локальный HTTPS-адрес с частным IPv4, например https://192.168.1.12:7411.",
			sameAddress:    "Этот адрес уже используется.",
			httpPort:       "Этот порт отвечает по HTTP. Укажите HTTPS-адрес из настроек сервера.",
			missingKey:     "В прежнем подключении отсутствует проверенный ключ сервера.",
			changedKey:     "Ключ сервера отличается от сохранённого. Проверьте адрес и сервер.",
			ownerProof:     "Новый сервер не подтвердил прежний ключ доступа владельца.",
			wrongProfile:   "Новый сервер не подтвердил ваш прежний профиль.",
			unavailable:    "Не удалось проверить новый адрес. Проверьте адрес сервера и подключение к локальной сети.",
			openFailed:     switchLibraryOpenFailed,
			switchFailed:   switchLibraryChangeFailed,
		}
	}
}

func (text migrationText) connectionError(err error) string {
	switch {
	case errors.Is(err, errMigrationNoConnection):
		return text.noConnection
	case errors.Is(err, errMigrationAddress):
		return text.invalidAddress
	case errors.Is(err, errMigrationSameAddress):
		return text.sameAddress
	case errors.Is(err, http.ErrSchemeMismatch):
		return text.httpPort
	case errors.Is(err, errMigrationMissingKey):
		return text.missingKey
	case errors.Is(err, errServerKeyChanged):
		return text.changedKey
	case errors.Is(err, errMigrationOwnerProof):
		return text.ownerProof
	case errors.Is(err, errMigrationProfile):
		return text.wrongProfile
	default:
		return text.unavailable
	}
}
