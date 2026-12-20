package main

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
)

type androidLanguage string

func androidScreenLanguage(preferred []string) androidLanguage {
	return androidLanguage(i18n.Match(preferred, []string{"ru", "en", "kk"}))
}

func (a *mobileApp) nativeAndroidLanguage() androidLanguage {
	return a.session.nativeAndroidLanguage()
}

func (s *readerSession) nativeAndroidLanguage() androidLanguage {
	if language := s.screenLanguage(""); language != "" {
		return language
	}
	return androidScreenLanguage(mygo.App.PreferredLanguages())
}

func (s *readerSession) screenLanguage(system androidLanguage) androidLanguage {
	if s != nil && s.local != nil {
		switch language := s.local.preferences.Snapshot().Appearance.Language; language {
		case "en", "ru", "kk":
			return androidLanguage(language)
		}
	}
	return system
}

func (language androidLanguage) tr(ru, en, kk string) string {
	switch language {
	case "en":
		return en
	case "kk":
		return kk
	default:
		return ru
	}
}

func (language androidLanguage) connectionStatus(message string) string {
	if language != "en" && language != "kk" || message == "" {
		return message
	}
	if translated, ok := connectionStatusByMessage[message]; ok {
		return language.tr(message, translated[0], translated[1])
	}
	prefix := ""
	if detail, ok := strings.CutPrefix(message, "Устройство получило доступ. "); ok {
		prefix = language.tr("", "Device access was granted. ", "Құрылғыға рұқсат берілді. ")
		message = detail
	} else if detail, ok := strings.CutPrefix(message, "Вход выполнен. "); ok {
		prefix = language.tr("", "You signed in. ", "Жүйеге кірдіңіз. ")
		message = detail
	}
	if translated, ok := connectionStatusByMessage[message]; ok {
		return prefix + language.tr(message, translated[0], translated[1])
	}
	return prefix + language.tr("", "Could not connect. Check the server address and your access details.",
		"Қосылу мүмкін болмады. Сервер мекенжайы мен кіру деректерін тексеріңіз.")
}

// Ошибки протокола и тесты сохраняют исходные сообщения. Перевод нужен только при показе на экране.
var connectionStatusByMessage = map[string][2]string{
	serverAddressEditorError: {"Could not open the server address field.", "Сервер мекенжайы өрісін ашу мүмкін болмады."},
	"Проверьте сохранённое подключение в настройках.":                                                  {"Check your saved connection in Settings.", "Баптауларда сақталған қосылымды тексеріңіз."},
	"Введите адрес сервера из настроек LibreShelf":                                                     {"Enter the server address from Foliowake settings.", "Foliowake баптауларындағы сервер мекенжайын енгізіңіз."},
	"Нужен адрес LibreShelf в локальной сети, например 192.168.1.12:19560":                             {"Enter a local Foliowake address, such as 192.168.1.12:19560.", "Foliowake жергілікті мекенжайын енгізіңіз. Мысалы, 192.168.1.12:19560."},
	"Введите частный IPv4-адрес из настроек сервера LibreShelf":                                        {"Enter the private IPv4 address from Foliowake server settings.", "Foliowake сервері баптауларындағы жеке IPv4 мекенжайын енгізіңіз."},
	"Номер порта отсутствует":                                                                          {"Enter the port number.", "Порт нөмірін енгізіңіз."},
	"Порт должен быть от 1 до 65535":                                                                   {"The port must be between 1 and 65535.", "Порт нөмірі 1 мен 65535 аралығында болуы керек."},
	"Не удалось прочитать ссылку на книгу":                                                             {"Could not read the book link.", "Кітап сілтемесін оқу мүмкін болмады."},
	"В ссылке LibreShelf есть неизвестный или повторяющийся параметр":                                  {"The link has an unknown or repeated parameter.", "Сілтемеде белгісіз немесе қайталанған параметр бар."},
	"Неверный идентификатор книги":                                                                     {"The book ID is invalid.", "Кітап идентификаторы жарамсыз."},
	"Ссылка на страницу требует номера и идентификатора книги":                                         {"A page link needs a page number and a book ID.", "Бет сілтемесіне бет нөмірі мен кітап идентификаторы қажет."},
	"QR-код не содержит корректных данных подключения LibreShelf":                                      {"The QR code has no valid Foliowake connection details.", "QR кодында Foliowake қосылымына жарамды деректер жоқ."},
	"QR-код содержит неизвестные или повторяющиеся данные":                                             {"The QR code has unknown or repeated data.", "QR кодында белгісіз немесе қайталанған деректер бар."},
	"Токен QR-кода отличается от введённого токена":                                                    {"The token in the QR code differs from the one you entered.", "QR кодындағы токен енгізілген токенге сәйкес келмейді."},
	"Проверьте защищённое приглашение из настроек LibreShelf":                                          {"Check the secure invitation from Foliowake settings.", "Foliowake баптауларындағы қорғалған шақыруды тексеріңіз."},
	"Проверьте токен доступа из настроек сервера LibreShelf":                                           {"Check the access token from Foliowake server settings.", "Foliowake сервері баптауларындағы кіру токенін тексеріңіз."},
	"Введите токен доступа или отсканируйте QR-код подключения":                                        {"Enter an access token or scan the connection QR code.", "Кіру токенін енгізіңіз немесе қосылу QR кодын сканерлеңіз."},
	"Заполните профиль и сохраните пароль перед созданием учётной записи.":                             {"Fill in your profile and save your password before creating an account.", "Есептік жазба жасамас бұрын профильді толтырып, құпиясөзді сақтаңыз."},
	"Подключитесь к серверу, чтобы открыть книгу из QR-кода.":                                          {"Connect to the server to open the book from the QR code.", "QR кодтағы кітапты ашу үшін серверге қосылыңыз."},
	"Введите адрес почты вручную.":                                                                     {"Enter your email address manually.", "Электрондық пошта мекенжайын қолмен енгізіңіз."},
	"Введите никнейм или почту":                                                                        {"Enter your username or email address.", "Пайдаланушы атын немесе электрондық поштаны енгізіңіз."},
	"Введите никнейм и почту для регистрации":                                                          {"Enter a username and email address to register.", "Тіркелу үшін пайдаланушы аты мен электрондық поштаны енгізіңіз."},
	"Введите пароль учётной записи":                                                                    {"Enter your account password.", "Есептік жазбаңыздың құпиясөзін енгізіңіз."},
	"Введите шестизначный код из приложения-аутентификатора":                                           {"Enter the six-digit code from your authenticator app.", "Аутентификатор қолданбасындағы алты таңбалы кодты енгізіңіз."},
	"Не удалось открыть защищённое соединение. Проверьте адрес и сеть Wi-Fi":                           {"Could not open a secure connection. Check the address and Wi-Fi.", "Қорғалған қосылым орнатылмады. Мекенжай мен Wi-Fi желісін тексеріңіз."},
	"Сервер не ответил по HTTPS. Сверьте защищённый адрес в LibreShelf на компьютере":                  {"The server did not respond over HTTPS. Check the secure address on your computer.", "Сервер HTTPS арқылы жауап бермеді. Компьютердегі қорғалған мекенжайды тексеріңіз."},
	"Сертификат не подходит для этого адреса или даты. Сверьте адрес и время, затем повторите вход":    {"The certificate does not match the address or date. Check the address and time, then try again.", "Сертификат мекенжайға немесе күнге сәйкес келмейді. Мекенжай мен уақытты тексеріп, қайта кіріп көріңіз."},
	"Защищённое подключение не установлено. Проверьте адрес сервера и сеть Wi-Fi":                      {"Could not connect securely. Check the server address and Wi-Fi.", "Қорғалған қосылым орнатылмады. Сервер мекенжайы мен Wi-Fi желісін тексеріңіз."},
	"Слишком много попыток. Повторите вход позже":                                                      {"Too many attempts. Try signing in again later.", "Әрекет саны тым көп. Кейінірек қайта кіріп көріңіз."},
	"Сервер не ответил на запрос входа":                                                                {"The server did not respond to sign-in.", "Сервер жүйеге кіру сұрауына жауап бермеді."},
	"Не удалось войти. Проверьте пароль и введите актуальный одноразовый код":                          {"Could not sign in. Check your password and enter a current one-time code.", "Жүйеге кіру мүмкін болмады. Құпиясөзді тексеріп, жарамды бір реттік кодты енгізіңіз."},
	"Проверьте данные учётной записи и приглашение":                                                    {"Check your account details and invitation.", "Есептік жазба деректері мен шақыруды тексеріңіз."},
	"Сервер недоступен. Проверьте адрес и подключение к той же сети":                                   {"The server is unavailable. Check its address and connect to the same network.", "Сервер қолжетімсіз. Мекенжайды тексеріп, сол желіге қосылыңыз."},
	"Сеанс доступа недействителен. Войдите снова в настройках сервера":                                 {"The session is no longer valid. Sign in again in server settings.", "Сеанс жарамсыз. Сервер баптауларында жүйеге қайта кіріңіз."},
	"Сервер отклонил доступ. Проверьте настройки мобильного сервера":                                   {"The server refused access. Check mobile server settings.", "Сервер кіруге рұқсат бермеді. Мобильді сервер баптауларын тексеріңіз."},
	"По указанному адресу не отвечает мобильный сервер LibreShelf":                                     {"The Foliowake mobile server did not respond at this address.", "Бұл мекенжайда Foliowake мобильді сервері жауап бермеді."},
	"Защищённое хранилище устройства недоступно":                                                       {"Secure storage is unavailable on this device.", "Құрылғының қорғалған қоймасы қолжетімсіз."},
	"Не удалось открыть ключ устройства в защищённом хранилище":                                        {"Could not open the device key in secure storage.", "Қорғалған қоймадағы құрылғы кілтін ашу мүмкін болмады."},
	"Проверяем подключение к серверу…":                                                                 {"Checking the server connection…", "Серверге қосылым тексеріліп жатыр…"},
	"Проверяем данные для входа…":                                                                      {"Checking your sign-in details…", "Кіру деректері тексеріліп жатыр…"},
	"Вход выполнен. Проверяем доступ к библиотеке…":                                                    {"You signed in. Checking library access…", "Жүйеге кірдіңіз. Кітапханаға кіру рұқсаты тексеріліп жатыр…"},
	"Устройство подключено. Проверяем доступ к библиотеке…":                                            {"Device connected. Checking library access…", "Құрылғы қосылды. Кітапханаға кіру рұқсаты тексеріліп жатыр…"},
	"Открываем библиотеку…":                                                                            {"Opening the library…", "Кітапхана ашылып жатыр…"},
	"Не удалось восстановить данные приглашения":                                                       {"Could not recover the invitation details.", "Шақыру деректерін қалпына келтіру мүмкін болмады."},
	"Сервер отклонил подключение устройства. Проверьте домашнюю сеть и доступ устройства в LibreShelf": {"The server refused this device. Check your home network and device access in Foliowake.", "Сервер құрылғыны қосудан бас тартты. Үй желісі мен Foliowake қолданбасындағы құрылғы рұқсаттарын тексеріңіз."},
	errAccountHTTPS.Error():            {"To sign in with a password, use the HTTPS address from Foliowake settings.", "Құпиясөзбен кіру үшін Foliowake баптауларындағы HTTPS мекенжайын пайдаланыңыз."},
	errAccountPin.Error():              {"Could not verify the server key. Check the Foliowake address.", "Сервер кілтін тексеру мүмкін болмады. Foliowake мекенжайын тексеріңіз."},
	errServerKeyChanged.Error():        {"The server key differs from the saved key. Check the server before connecting.", "Сервер кілті сақталған кілтке сәйкес келмейді. Қосылмас бұрын серверді тексеріңіз."},
	errTOTPRequired.Error():            {"Enter a code from your authenticator app.", "Аутентификатор қолданбасындағы кодты енгізіңіз."},
	errDeviceInvite.Error():            {"The device invitation is invalid or has expired.", "Құрылғы шақыруы жарамсыз немесе мерзімі өткен."},
	errDeviceRetry.Error():             {"Could not connect the device. Check Wi-Fi and open the invitation again.", "Құрылғыны қосу мүмкін болмады. Wi-Fi желісін тексеріп, шақыруды қайта ашыңыз."},
	errDeviceNoProfile.Error():         {"The server has not confirmed the device profile yet.", "Сервер құрылғы профилін әлі растаған жоқ."},
	errDirectDeviceUnavailable.Error(): {"This server cannot connect a device by address. Update Foliowake on your computer or use a QR invitation.", "Бұл сервер құрылғыны мекенжай арқылы қоса алмайды. Компьютердегі Foliowake қолданбасын жаңартыңыз немесе QR шақыруын пайдаланыңыз."},
	switchLibraryOpenFailed:            {"Could not open your local library. Check the free space on this device.", "Жергілікті кітапхананы ашу мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз."},
	switchLibraryChangeFailed:          {"Could not switch libraries. Check the free space on this device.", "Кітапхананы ауыстыру мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз."},
}
