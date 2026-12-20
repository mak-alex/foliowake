// Чистые преобразования используются интерфейсом и проверяются независимо от DOM.
export function escapeHTML(value = "") {
  return String(value ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
}
// Codes are shared by the HTTP API and the Android gateway. Unknown details remain visible.
const apiErrorLabels = {
  audiobook_folder_owner: ["Owner access required to import an audiobook", "Аудиокітапты импорттау үшін иесінің рұқсаты қажет"],
  auth_unavailable: ["Sign-in unavailable", "Кіру қолжетімсіз"],
  device_connect_unavailable: ["Device connection unavailable", "Құрылғыны қосу қолжетімсіз"],
  device_profile: ["Account required", "Есептік жазба қажет"],
  device_revoked: ["Device access revoked", "Құрылғыға кіру рұқсаты қайтарылған"],
  folder_enrich_busy: ["Folder scan or metadata extraction is in progress", "Папканы тексеру немесе метадеректерді алу жүріп жатыр"],
  folder_enrich_unavailable: ["Folder metadata extraction unavailable", "Папка метадеректерін алу қолжетімсіз"],
  inpx_unavailable: ["Library index unavailable", "Кітапхана индексі қолжетімсіз"],
  invalid_device_token: ["Invalid device key", "Құрылғы кілті жарамсыз"],
  invalid_invite: ["Invalid invitation", "Шақыру жарамсыз"],
  invalid_registration: ["Invalid account details", "Есептік жазба деректері жарамсыз"],
  invalid_credentials: ["Invalid credentials", "Кіру деректері жарамсыз"],
  lan_reader_policy_owner: ["Owner access required to manage guest sources", "Қонақтарға арналған дереккөздерді басқару үшін иесінің рұқсаты қажет"],
  narration_install_busy: ["Voice installation in progress", "Дауыс орнатылып жатыр"],
  narration_install_owner: ["Owner access required to install server voices", "Сервер дауыстарын орнату үшін иесінің рұқсаты қажет"],
  narration_install_unavailable: ["Voice installation unavailable", "Дауыс орнату қолжетімсіз"],
  ocr_requires_secure: ["Secure connection required for OCR", "Мәтінді тану үшін қорғалған қосылым қажет"],
  opds_publication_owner: ["Owner access required to manage OPDS", "OPDS басқару үшін иесінің рұқсаты қажет"],
  release_check_desktop: ["Local desktop application required", "Жергілікті жұмыс үстелі қолданбасы қажет"],
  release_check_owner: ["Owner access required to check updates", "Жаңартуларды тексеру үшін иесінің рұқсаты қажет"],
  release_check_running: ["Update check in progress", "Жаңартулар тексеріліп жатыр"],
  release_check_unavailable: ["Update check unavailable", "Жаңартуларды тексеру қолжетімсіз"],
  source_scan_active: ["Source scan in progress", "Дереккөз тексеріліп жатыр"],
  too_many_attempts: ["Too many sign-in attempts", "Кіру әрекеті тым көп"],
  totp_required: ["Authenticator code required", "Аутентификатор коды қажет"],
  upgrade_required: ["Secure HTTPS connection required", "Қорғалған HTTPS қосылымы қажет"],
  invalid_request: ["Invalid request", "Жарамсыз сұрау"],
  not_found: ["Resource not found", "Ресурс табылмады"],
  position_conflict: ["Reading position conflict", "Оқу орнының қайшылығы"],
  annotation_conflict: ["Annotation conflict", "Жазба қайшылығы"],
  collection_conflict: ["Collection conflict", "Жинақ қайшылығы"],
  shelf_delete_study_notes: ["The shelf contains study notes", "Сөреде конспектілер бар"],
  study_note_conflict: ["Study note conflict", "Конспект қайшылығы"],
  study_quote_conflict: ["Quote conflict", "Дәйексөз қайшылығы"],
  metadata_conflict: ["Metadata conflict", "Метадеректер қайшылығы"],
  timeout: ["Request timed out", "Сұраудың күту уақыты аяқталды"],
  cancelled: ["Operation cancelled", "Әрекет тоқтатылды"],
  server_unavailable: ["Server unavailable", "Сервер қолжетімсіз"],
  mobile_server: ["Home server error", "Үй серверінің қатесі"],
  server_timeout: ["Server request timed out", "Сервер жауабын күту уақыты аяқталды"],
  discovery_timeout: ["Selection request timed out", "Топтаманы күту уақыты аяқталды"],
  offline: ["A server connection is required", "Серверге қосылу қажет"],
  offline_book: ["Book unavailable offline", "Кітап офлайн қолжетімсіз"],
  session_expired: ["Session expired", "Сеанс мерзімі аяқталды"],
  session_closed: ["Session closed", "Сеанс жабылды"],
  reader_not_found: ["Reading session unavailable", "Оқу сеансы қолжетімсіз"],
  invalid_book: ["Invalid book", "Жарамсыз кітап"],
  invalid_client: ["Invalid client", "Жарамсыз клиент"],
  route_unavailable: ["Feature unavailable", "Функция қолжетімсіз"],
  book_not_local: ["Book not saved on this device", "Кітап осы құрылғыда сақталмаған"],
  storage: ["Could not save data", "Деректерді сақтау мүмкін болмады"],
  review_cards_unavailable: ["Review cards unavailable", "Қайталау карточкалары қолжетімсіз"],
  note_conflict: ["Note conflict", "Жазба қайшылығы"],
  notes_changed: ["Notes changed", "Жазбалар өзгерді"],
  invalid_notes_export_format: ["Invalid notes export format", "Жазба экспортының пішімі жарамсыз"],
  notes_export_failed: ["Could not export notes", "Жазбаларды экспорттау мүмкін болмады"],
  notes_export_in_progress: ["Notes export in progress", "Жазбалар экспортталып жатыр"],
  notes_export_unavailable: ["Notes export unavailable", "Жазбаларды экспорттау қолжетімсіз"],
  invalid_study_note: ["Invalid study note", "Конспект жарамсыз"],
  study_quote_unavailable: ["Quote unavailable", "Дәйексөз қолжетімсіз"],
  study_unavailable: ["Study notes unavailable", "Конспектілер қолжетімсіз"],
  audio_download_busy: ["An audiobook download is in progress", "Аудиокітап жүктеліп жатыр"],
  audio_download_failed: ["Audiobook download failed", "Аудиокітапты жүктеу сәтсіз аяқталды"],
  invalid_audio: ["Invalid audio response", "Аудио жауабы жарамсыз"],
  narration_format: ["Narration unavailable for this format", "Бұл пішімде дыбыстау қолжетімсіз"],
  narration_unavailable: ["Narration unavailable", "Дыбыстау қолжетімсіз"],
  narration_busy: ["Narration service is busy", "Дыбыстау қызметі бос емес"],
  narration_failed: ["Narration failed", "Дыбыстау сәтсіз аяқталды"],
  model_busy: ["Voice model in use", "Дауыс моделі пайдаланылып жатыр"],
  model_forbidden: ["Voice model access denied", "Дауыс моделіне қолжетімділік жоқ"],
  model_invalid: ["Invalid voice model", "Дауыс моделі жарамсыз"],
  model_unavailable: ["Voice model unavailable", "Дауыс моделі қолжетімсіз"],
  model_install_failed: ["Could not install the model", "Модельді орнату мүмкін болмады"],
  ocr_book_changed: ["PDF version changed", "PDF нұсқасы өзгерді"],
  ocr_unavailable: ["OCR unavailable", "Мәтінді тану қолжетімсіз"],
  pdf_text: ["PDF text unavailable", "PDF мәтіні қолжетімсіз"],
  pdf_timeout: ["PDF processing timed out", "PDF өңдеу уақыты аяқталды"],
  pdf_busy: ["PDF queue is busy", "PDF өңдеу кезегі бос емес"],
  pdf_memory: ["Insufficient memory to process PDF", "PDF өңдеуге жад жеткіліксіз"],
  pdf_operation: ["PDF operation unavailable", "PDF әрекеті қолжетімсіз"],
  opds_download_failed: ["OPDS download failed", "OPDS жүктеуі сәтсіз аяқталды"],
  opds_unavailable: ["OPDS unavailable", "OPDS қолжетімсіз"],
  diagnostics_unavailable: ["Diagnostics unavailable", "Диагностика қолжетімсіз"],
  share_unavailable: ["Sharing unavailable", "Бөлісу қолжетімсіз"],
  qr_unavailable: ["QR code unavailable", "QR коды қолжетімсіз"],
  owner_required: ["Owner access required", "Иесінің рұқсаты қажет"],
  nearby_address: ["Local network address unavailable", "Жергілікті желі мекенжайы қолжетімсіз"],
  nearby_job: ["Transfer unavailable", "Тасымалдау қолжетімсіз"],
  nearby_transfer: ["Transfer failed", "Тасымалдау сәтсіз аяқталды"],
  update_unavailable: ["Update unavailable", "Жаңарту қолжетімсіз"],
};

// Translate exact firmware/server messages as well, including the same messages in status objects.
const apiErrorDetails = {
  "подключение без пароля доступно в приложении по защищённому адресу домашнего сервера": ["Passwordless connection is available in the app via the secure home server address", "Құпиясөзсіз қосылу қолданбада үй серверінің қорғалған мекенжайы арқылы қолжетімді"],
  "импорт папки mp3 доступен владельцу в защищённом подключении": ["The owner can import an MP3 folder over a secure connection", "Иесі MP3 папкасын қорғалған қосылым арқылы импорттай алады"],
  "личный индекс пока недоступен": ["The personal index is not available yet", "Жеке индекс әзірге қолжетімсіз"],
  "установка голосов доступна владельцу в защищённом подключении": ["The owner can install voices over a secure connection", "Иесі дауыстарды қорғалған қосылым арқылы орната алады"],
  "не удалось изменить задачу для этой подпапки": ["Could not change the job for this subfolder", "Осы ішкі папканың тапсырмасын өзгерту мүмкін болмады"],
  "индекс пока недоступен": ["The index is not available yet", "Индекс әзірге қолжетімсіз"],
  "фоновая проверка доступна в локальном настольном приложении": ["Background update checks are available in the local desktop app", "Фондық жаңарту тексерісі жергілікті жұмыс үстелі қолданбасында қолжетімді"],
  "проверка обновлений уже выполняется": ["An update check is already running", "Жаңартуларды тексеру жүріп жатыр"],
  "двухфакторная защита доступна для учётных записей": ["Two-factor authentication is available for accounts", "Есептік жазбалар үшін екі факторлы аутентификация қолжетімді"],
  "распознавание pdf доступно в защищённом подключении": ["PDF text recognition is available over a secure connection", "PDF мәтінін тану қорғалған қосылымда қолжетімді"],
  "проверка обновлений доступна владельцу в защищённом подключении": ["The owner can check for updates over a secure connection", "Иесі жаңартуларды қорғалған қосылым арқылы тексере алады"],
  "гостевыми источниками управляет владелец в защищённом подключении": ["The owner manages guest sources over a secure connection", "Иесі қонақтарға арналған дереккөздерді қорғалған қосылым арқылы басқарады"],
  "каталогом opds управляет владелец в защищённом подключении": ["The owner manages the OPDS catalog over a secure connection", "Иесі OPDS каталогын қорғалған қосылым арқылы басқарады"],
  "слишком много попыток входа, подождите минуту": ["Too many sign-in attempts. Wait a minute", "Кіру әрекеті тым көп. Бір минут күтіңіз"],
  "служба входа временно недоступна": ["Sign-in is temporarily unavailable", "Кіру қызметі уақытша қолжетімсіз"],
  "доступ устройства отозван владельцем библиотеки": ["The library owner revoked this device’s access", "Кітапхана иесі бұл құрылғының кіру рұқсатын қайтарып алды"],
  "неверный или уже используемый ключ устройства": ["The device key is invalid or already in use", "Құрылғы кілті жарамсыз немесе бұрыннан қолданыста"],
  "приглашение неверно, истекло или уже использовано": ["The invitation is invalid, expired, or already used", "Шақыру жарамсыз, мерзімі өткен немесе бұрын қолданылған"],
  "дождитесь окончания текущего обхода или извлечения сведений": ["Wait for the current scan or metadata extraction to finish", "Ағымдағы тексеру немесе метадеректерді алу аяқталғанша күтіңіз"],
  "дождитесь окончания текущего обновления источника": ["Wait for the current source update to finish", "Дереккөздің ағымдағы жаңартуы аяқталғанша күтіңіз"],
  "установка серверного голоса уже выполняется": ["A server voice is already being installed", "Сервер дауысы орнатылып жатыр"],
  "установщик серверных голосов недоступен": ["The server voice installer is unavailable", "Сервер дауыстарын орнату құралы қолжетімсіз"],
  "для учётной записи откройте защищённый адрес https": ["Open the secure HTTPS address for your account", "Есептік жазба үшін қорғалған HTTPS мекенжайын ашыңыз"],
  "для подключения и управления устройствами откройте защищённый адрес https": ["Open the secure HTTPS address to connect and manage devices", "Құрылғыларды қосу және басқару үшін қорғалған HTTPS мекенжайын ашыңыз"],
  "для новой учётной записи укажите никнейм из 2–32 букв, цифр или знаков ._-, кроме имени владельца": ["For a new account, choose a nickname of 2–32 letters, digits or ._- characters, other than the owner’s name", "Жаңа есептік жазбаға иесінің атынан бөлек 2–32 әріптен, саннан немесе ._- таңбаларынан тұратын лақап ат таңдаңыз"],
  "укажите корректный адрес электронной почты": ["Enter a valid email address", "Жарамды электрондық пошта мекенжайын енгізіңіз"],
  "введите непустой пароль объёмом до 512 байт без управляющих символов": ["Enter a non-empty password of up to 512 bytes without control characters", "Басқару таңбалары жоқ, көлемі 512 байттан аспайтын бос емес құпиясөз енгізіңіз"],
  "проверьте никнейм, почту, пароль и код": ["Check your nickname, email, password and code", "Лақап атыңызды, электрондық поштаңызды, құпиясөзіңізді және кодты тексеріңіз"],
  "введите код из приложения-аутентификатора": ["Enter the code from your authenticator app", "Аутентификатор қолданбасындағы кодты енгізіңіз"],
  "никнейм или почта уже используются": ["The nickname or email is already in use", "Лақап ат немесе электрондық пошта бұрыннан қолданыста"],
  "подтвердите установку серверного голоса и загрузку файлов": ["Confirm the server voice installation and file download", "Сервер дауысын орнатуды және файлдарды жүктеуді растаңыз"],
  "выберите shtorm slow q8 или fast q8": ["Choose Shtorm Slow Q8 or Fast Q8", "Shtorm Slow Q8 немесе Fast Q8 таңдаңыз"],
  "выберите доступный адрес локальной сети": ["Choose an available local network address", "Қолжетімді жергілікті желі мекенжайын таңдаңыз"],
  "порт должен быть в диапазоне 0–65535": ["The port must be between 0 and 65535", "Порт 0–65535 аралығында болуы керек"],
  "некорректное приглашение": ["Invalid invitation", "Шақыру жарамсыз"],
  "сначала запустите сервер в настройках": ["Start the server in Settings first", "Алдымен баптауларда серверді іске қосыңыз"],
  "сначала запустите мобильный сервер в настройках": ["Start the mobile server in Settings first", "Алдымен баптауларда мобильді серверді іске қосыңыз"],
  "защищённый адрес недоступен": ["The secure address is unavailable", "Қорғалған мекенжай қолжетімсіз"],
  "защищённый адрес в локальной сети недоступен": ["The secure address is unavailable on the local network", "Қорғалған мекенжай жергілікті желіде қолжетімсіз"],
  "выберите книгу для ссылки": ["Choose a book for the link", "Сілтеме үшін кітапты таңдаңыз"],
  "связь с сервером потеряна": ["Connection to the server was lost", "Сервермен байланыс үзілді"],
  "сервер недоступен": ["Server unavailable", "Сервер қолжетімсіз"],
  "домашний сервер недоступен": ["Home server unavailable", "Үй сервері қолжетімсіз"],
  "сервер не успел обработать запрос. попробуйте ещё раз": ["The server took too long to respond. Try again", "Сервер сұрауды уақытында өңдей алмады. Қайта көріңіз"],
  "сервер не успел подготовить подборку": ["The server took too long to prepare the selection", "Сервер топтаманы уақытында дайындай алмады"],
  "это действие доступно после подключения к серверу": ["Connect to the server to use this action", "Бұл әрекетті орындау үшін серверге қосылыңыз"],
  "книга ещё не сохранена на устройстве": ["The book is not saved on this device yet", "Кітап осы құрылғыда әлі сақталмаған"],
  "файл книги ещё не сохранён на устройстве": ["The book file is not saved on this device yet", "Кітап файлы осы құрылғыда әлі сақталмаған"],
  "сеанс доступа истёк. подключитесь к серверу заново": ["Session expired. Reconnect to the server", "Сеанс мерзімі аяқталды. Серверге қайта қосылыңыз"],
  "сеанс доступа истёк. войдите снова в настройках сервера": ["Session expired. Sign in again in the server settings", "Сеанс мерзімі аяқталды. Сервер баптауларында қайта кіріңіз"],
  "сеанс доступа истёк. вернитесь к подключению и введите актуальный токен": ["Session expired. Return to connection settings and enter the current token", "Сеанс мерзімі аяқталды. Қосылым баптауларына оралып, ағымдағы токенді енгізіңіз"],
  "сеанс библиотеки закрыт": ["Library session closed", "Кітапхана сеансы жабылды"],
  "сессия чтения завершена": ["Reading session ended", "Оқу сеансы аяқталды"],
  "сессия чтения завершена; откройте книгу повторно": ["Reading session ended. Reopen the book", "Оқу сеансы аяқталды. Кітапты қайта ашыңыз"],
  "позиция уже сохранена в другом сеансе": ["Reading position has already been saved in another session", "Оқу орны басқа сеанста сақталып қойған"],
  "позиция уже изменена на этом устройстве": ["Reading position has already changed on this device", "Оқу орны осы құрылғыда өзгертілген"],
  "статус чтения уже изменён на этом устройстве": ["Reading status has already changed on this device", "Оқу күйі осы құрылғыда өзгертілген"],
  "заметка уже изменена в другом сеансе": ["The annotation has already changed in another session", "Жазба басқа сеанста өзгертілген"],
  "коллекция изменилась на другом устройстве": ["The collection changed on another device", "Жинақ басқа құрылғыда өзгерді"],
  "на полке есть конспекты. для удаления откройте полку в браузере": ["This shelf contains study notes. Open the shelf in a browser to delete it", "Сөреде конспектілер бар. Оны жою үшін сөрені браузерде ашыңыз"],
  "конспект изменён в другом сеансе": ["The study note changed in another session", "Конспект басқа сеанста өзгертілген"],
  "выбранная цитата изменилась или недоступна": ["The selected quote has changed or is unavailable", "Таңдалған дәйексөз өзгерді немесе қолжетімсіз"],
  "подключитесь к серверу, чтобы сохранить аудиокнигу": ["Connect to the server to save the audiobook", "Аудиокітапты сақтау үшін серверге қосылыңыз"],
  "сначала завершите сохранение другой аудиокниги": ["Finish saving the other audiobook first", "Алдымен басқа аудиокітапты сақтап аяқтаңыз"],
  "для озвучки подключитесь к домашнему серверу": ["Connect to your home server for narration", "Дыбыстау үшін үй серверіне қосылыңыз"],
  "озвучка доступна для текстовых книг": ["Narration is available for text books", "Дыбыстау мәтіні бар кітаптарға қолжетімді"],
  "для фоновой озвучки нужна текстовая книга, сохранённая на устройстве": ["Background narration needs a text book saved on this device", "Фондық дыбыстау үшін құрылғыда сақталған мәтіні бар кітап қажет"],
  "подготовка озвучки требует сохранённой текстовой книги и подключения к домашнему серверу": ["Saving narration requires a saved text book and a home server connection", "Дыбыстауды сақтау үшін мәтіні бар сақталған кітап пен үй серверіне қосылым қажет"],
  "недопустимые глава или голос озвучки": ["Invalid narration chapter or voice", "Дыбыстау тарауы немесе дауысы жарамсыз"],
  "сначала завершите или отмените текущую подготовку озвучки": ["Finish or cancel the current narration preparation first", "Алдымен ағымдағы дыбыстауды дайындауды аяқтаңыз немесе тоқтатыңыз"],
  "время подготовки главы истекло": ["Chapter preparation timed out. Try again", "Тарауды дайындау уақыты аяқталды. Қайта көріңіз"],
  "глава слишком длинная для подготовки целиком": ["The chapter is too long to prepare in full", "Тарау толығымен дайындауға тым ұзын"],
  "в этой главе нет текста для озвучки": ["There is no text to narrate in this chapter", "Бұл тарауда дыбысталатын мәтін жоқ"],
  "в кеше недостаточно места для всей главы": ["There is not enough cache space for the whole chapter", "Бүкіл тарауға кэште орын жеткіліксіз"],
  "позиция озвучки недоступна в этой редакции книги": ["The narration position is unavailable in this edition", "Кітаптың бұл басылымында дыбыстау орны қолжетімсіз"],
  "недопустимая скорость воспроизведения": ["Invalid playback speed", "Ойнату жылдамдығы жарамсыз"],
  "неизвестная команда плеера": ["Unknown playback command", "Ойнатқыш пәрмені белгісіз"],
  "не удалось выделить место для плеера": ["Could not reserve space for playback", "Ойнатуға орын бөлу мүмкін болмады"],
  "место чтения изменилось; откройте книгу повторно": ["The reading position changed. Reopen the book", "Оқу орны өзгерді. Кітапты қайта ашыңыз"],
  "не удалось сохранить позицию озвучивания": ["Could not save the narration position", "Дыбыстау орнын сақтау мүмкін болмады"],
  "этот фрагмент озвучки не сохранён на устройстве; подготовьте главу при подключении к серверу": ["This narration clip is not saved on the device. Prepare the chapter while connected to the server", "Бұл дыбыстау үзіндісі құрылғыда сақталмаған. Серверге қосылғанда тарауды дайындаңыз"],
  "сервер не вернул фрагмент opus для сохранения": ["The server did not return an Opus clip to save", "Сервер сақтауға арналған Opus үзіндісін қайтармады"],
  "домашний сервер не смог продолжить озвучивание": ["The home server could not continue narration", "Үй сервері дыбыстауды жалғастыра алмады"],
  "сервер вернул wav; для подготовки главы нужен кодировщик opus на сервере": ["The server returned WAV. Chapter preparation requires an Opus encoder on the server", "Сервер WAV қайтарды. Тарауды дайындау үшін серверде Opus кодтағышы қажет"],
  "сервер озвучки вернул неизвестный формат аудио": ["The narration server returned an unknown audio format", "Дыбыстау сервері белгісіз аудио пішімін қайтарды"],
  "не удалось полностью получить фрагмент озвучки": ["Could not receive the full narration clip", "Дыбыстау үзіндісін толық алу мүмкін болмады"],
  "сервер вернул фрагмент ogg без звука opus": ["The server returned an Ogg clip without Opus audio", "Сервер Opus аудиосы жоқ Ogg үзіндісін қайтарды"],
  "настройки произношения сервера отличаются от устройства": ["The server pronunciation settings differ from the device", "Сервердің айтылым баптаулары құрылғыдан өзгеше"],
  "не удалось сохранить фрагмент озвучки на устройстве": ["Could not save the narration clip on the device", "Дыбыстау үзіндісін құрылғыда сақтау мүмкін болмады"],
  "не удалось сохранить фрагмент для воспроизведения": ["Could not save the clip for playback", "Ойнатуға арналған үзіндіні сақтау мүмкін болмады"],
  "модель озвучивания не установлена на сервере libreshelf": ["The narration model is not installed on the Foliowake server", "Дыбыстау моделі Foliowake серверінде орнатылмаған"],
  "неизвестный голос озвучивания": ["Unknown narration voice", "Дыбыстау дауысы белгісіз"],
  "озвучивание занято; повторите через несколько секунд": ["Narration is busy. Try again in a few seconds", "Дыбыстау бос емес. Бірнеше секундтан кейін қайта көріңіз"],
  "локальная модель не смогла озвучить фрагмент": ["The local model could not narrate the clip", "Жергілікті модель үзіндіні дыбыстай алмады"],
  "не удалось загрузить словарь ударений офлайн-голоса": ["Could not load the offline voice stress dictionary", "Офлайн дауыстың екпін сөздігін жүктеу мүмкін болмады"],
  "не указаны модель и фрагмент озвучивания": ["The model or narration clip is missing", "Модель немесе дыбыстау үзіндісі көрсетілмеген"],
  "некорректный фрагмент для локального озвучивания": ["Invalid clip for local narration", "Жергілікті дыбыстау үзіндісі жарамсыз"],
  "некорректный объём звука phonon": ["Invalid Phonon audio size", "Phonon аудио көлемі жарамсыз"],
  "не удалось сохранить аудиокнигу за отведённое время": ["Saving the audiobook timed out. Try again", "Аудиокітапты сақтау уақыты аяқталды. Қайта көріңіз"],
  "аудиокнига ещё не сохранена на устройстве": ["The audiobook is not saved on this device yet", "Аудиокітап осы құрылғыда әлі сақталмаған"],
  "некорректный идентификатор книги": ["Invalid book identifier", "Кітап идентификаторы жарамсыз"],
  "сервер не предоставил файл книги": ["The server did not provide the book file", "Сервер кітап файлын бермеді"],
  "офлайн можно сохранить только аудиокнигу": ["Only audiobooks can be saved with this action", "Бұл әрекетпен тек аудиокітапты сақтауға болады"],
  "файл пока недоступен на устройстве": ["The file is not available on this device yet", "Файл құрылғыда әлі қолжетімсіз"],
  "недостаточно места в локальной библиотеке": ["Not enough space in the local library", "Жергілікті кітапханада орын жеткіліксіз"],
  "сервер не предоставил файл книги или превышен лимит размера": ["The server did not provide the book file, or its size exceeds the limit", "Сервер кітап файлын бермеді немесе файл өлшемі шектен асып кетті"],
  "размер файла изменился на сервере": ["The file size changed on the server", "Серверде файл өлшемі өзгерді"],
  "сервер не сообщил размер аудиокниги": ["The server did not report the audiobook size", "Сервер аудиокітап көлемін хабарламады"],
  "размер файла не совпал с сообщённым сервером": ["The file size did not match the size reported by the server", "Файл өлшемі сервер хабарлаған көлемге сәйкес келмеді"],
  "на устройстве уже загружается другая модель": ["Another model is already downloading on this device", "Бұл құрылғыда басқа модель жүктеліп жатыр"],
  "хранилище моделей недоступно": ["Model storage is unavailable", "Модельдер қоймасы қолжетімсіз"],
  "загрузка модели доступна из приложения": ["Download the model from the app", "Модельді қолданбадан жүктеп алыңыз"],
  "выберите доступную модель shtorm": ["Choose an available Shtorm model", "Қолжетімді Shtorm моделін таңдаңыз"],
  "некорректный адрес файла модели": ["Invalid model file address", "Модель файлының мекенжайы жарамсыз"],
  "проверьте подключение к интернету и повторите загрузку": ["Check your internet connection and retry the download", "Интернет байланысын тексеріп, жүктеуді қайта көріңіз"],
  "размер файла модели не совпал": ["The model file size did not match", "Модель файлының көлемі сәйкес келмеді"],
  "проверьте свободное место на устройстве": ["Check the free space on the device", "Құрылғыдағы бос орынды тексеріңіз"],
  "не удалось обновить временный файл модели": ["Could not update the temporary model file", "Модельдің уақытша файлын жаңарту мүмкін болмады"],
  "не удалось создать файл модели": ["Could not create the model file", "Модель файлын жасау мүмкін болмады"],
  "загрузка прервалась. проверьте интернет и свободное место на устройстве": ["The download was interrupted. Check the internet connection and device free space", "Жүктеу тоқтады. Интернет байланысын және құрылғыдағы бос орынды тексеріңіз"],
  "контрольная сумма или размер файла модели не совпали": ["The model file checksum or size did not match", "Модель файлының бақылау сомасы немесе өлшемі сәйкес келмеді"],
  "не удалось сохранить модель на устройстве": ["Could not save the model on the device", "Модельді құрылғыда сақтау мүмкін болмады"],
  "не удалось сохранить проверенный файл модели": ["Could not save the verified model file", "Тексерілген модель файлын сақтау мүмкін болмады"],
  "после этой позиции нет текста для озвучки": ["There is no more text to narrate after this position", "Осы орыннан кейін дыбысталатын мәтін жоқ"],
  "распознавание pdf выполняется на подключённом сервере": ["PDF recognition runs on the connected server", "PDF мәтінін тану қосылған серверде орындалады"],
  "deadline: истекло время обработки pdf": ["PDF processing timed out. Try again", "PDF өңдеу уақыты аяқталды. Қайта көріңіз"],
  "busy: очередь отображения pdf занята": ["The PDF processing queue is busy. Try again", "PDF өңдеу кезегі бос емес. Қайта көріңіз"],
  "limit: недостаточно памяти для отображения страницы pdf": ["Not enough memory to display the PDF page. Close other apps and try again", "PDF бетін көрсетуге жад жеткіліксіз. Басқа қолданбаларды жауып, қайта көріңіз"],
  "nomethod: неизвестная операция pdf": ["Unknown PDF operation. Update the app", "Белгісіз PDF әрекеті. Қолданбаны жаңартыңыз"],
  "pdf: файл отсутствует в хранилище приложения": ["The PDF file is missing from app storage", "PDF файлы қолданба жадында жоқ"],
  "pdf: текстовый слой требует android 15": ["The text layer requires Android 15 or later", "Мәтін қабаты Android 15 немесе одан жаңа нұсқаны қажет етеді"],
  "pdf: истекло время извлечения текста pdf": ["PDF text extraction timed out. Try again", "PDF мәтінін шығару уақыты аяқталды. Қайта көріңіз"],
  "pdf: текст страницы превышает допустимый объём": ["Page text exceeds the allowed size", "Бет мәтіні рұқсат етілген көлемнен асады"],
  "pdf: не удалось обработать pdf": ["Could not process PDF", "PDF файлын өңдеу мүмкін болмады"],
  "некорректный диапазон pdf": ["Invalid PDF page range", "PDF беттерінің ауқымы жарамсыз"],
  "недоступен запрошенный текст pdf": ["The requested PDF text is unavailable", "Сұралған PDF мәтіні қолжетімсіз"],
  "слишком длинный запрос поиска pdf": ["The PDF search query is too long", "PDF іздеу сұрауы тым ұзын"],
  "на сервере нет соответствующего pdf": ["No matching PDF on the server", "Серверде сәйкес PDF жоқ"],
  "не удалось определить установленную версию foliowake": ["Could not determine the installed Foliowake version", "Орнатылған Foliowake нұсқасын анықтау мүмкін болмады"],
  "сервер вернул некорректное описание обновления": ["The server returned invalid update information", "Сервер жаңарту туралы жарамсыз ақпарат қайтарды"],
  "не удалось подготовить проверку обновления": ["Could not prepare the update check", "Жаңартуды тексеруді дайындау мүмкін болмады"],
  "сервер обновлений недоступен. повторите проверку позже": ["The update server is unavailable. Check again later", "Жаңарту сервері қолжетімсіз. Кейін қайта тексеріңіз"],
  "сервер не смог проверить обновление. повторите проверку позже": ["The server could not check for updates. Check again later", "Сервер жаңартуды тексере алмады. Кейін қайта тексеріңіз"],
  "обновление сейчас недоступно. проверьте наличие новой версии ещё раз": ["The update is unavailable. Check for a new version again", "Жаңарту қолжетімсіз. Жаңа нұсқаның бар-жоғын қайта тексеріңіз"],
  "не удалось скачать обновление. проверьте подключение": ["Could not download the update. Check your connection", "Жаңартуды жүктеу мүмкін болмады. Байланысты тексеріңіз"],
  "сервер изменил сборку. проверьте наличие обновления ещё раз": ["The server changed the build. Check for updates again", "Сервер жинақты өзгертті. Жаңартуды қайта тексеріңіз"],
  "не удалось сохранить установщик. проверьте свободное место на устройстве": ["Could not save the installer. Check free space on the device", "Орнатқышты сақтау мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз"],
  "загрузка обновления прервалась. проверьте подключение и свободное место": ["The update download was interrupted. Check your connection and free space", "Жаңартуды жүктеу тоқтады. Байланысты және бос орынды тексеріңіз"],
  "файл обновления скачан не полностью или изменился на сервере": ["The update file is incomplete or changed on the server", "Жаңарту файлы толық емес немесе серверде өзгерген"],
  "версия apk не совпадает с опубликованным выпуском github": ["The APK version does not match the published GitHub release", "APK нұсқасы GitHub-та жарияланған шығарылымға сәйкес келмейді"],
  "не удалось проверить стабильный выпуск github": ["Could not check the stable GitHub release", "GitHub-тағы тұрақты шығарылымды тексеру мүмкін болмады"],
  "github не вернул адрес стабильного выпуска": ["GitHub did not return the stable release address", "GitHub тұрақты шығарылым мекенжайын қайтармады"],
  "install: откройте libreshelf для установки обновления": ["Open Foliowake to install the update", "Жаңартуды орнату үшін Foliowake қолданбасын ашыңыз"],
  "install: установщик повреждён": ["The installer is damaged", "Орнатқыш бүлінген"],
  "install: не найдена более новая сборка libreshelf": ["No newer Foliowake build was found", "Foliowake қолданбасының жаңа жинағы табылмады"],
  "install: подпись обновления отличается от подписи приложения": ["The update signature does not match the app signature", "Жаңарту қолтаңбасы қолданба қолтаңбасына сәйкес келмейді"],
  "permission: разрешите установку для libreshelf, затем снова выберите обновление": ["Allow Foliowake to install apps, then choose the update again", "Foliowake қолданбасына орнатуға рұқсат беріп, жаңартуды қайта таңдаңыз"],
  "install: установщик android недоступен": ["The Android installer is unavailable", "Android орнатқышы қолжетімсіз"],
  "install: не удалось проверить обновление": ["Could not verify the update", "Жаңартуды тексеру мүмкін болмады"],
  "не удалось сохранить выбор": ["Could not save the selection", "Таңдауды сақтау мүмкін болмады"],
  "подключитесь к домашнему серверу libreshelf, чтобы поделиться ссылкой": ["Connect to your home Foliowake server to share a link", "Сілтемемен бөлісу үшін Foliowake үй серверіне қосылыңыз"],
  "не удалось открыть меню android. скопируйте ссылку вручную": ["Could not open the Android share menu. Copy the link manually", "Android бөлісу мәзірін ашу мүмкін болмады. Сілтемені қолмен көшіріңіз"],
  "не удалось открыть меню android. скопируйте приглашение вручную": ["Could not open the Android share menu. Copy the invitation manually", "Android бөлісу мәзірін ашу мүмкін болмады. Шақыруды қолмен көшіріңіз"],
  "не удалось открыть меню отправки книги на android": ["Could not open the Android book share menu", "Android жүйесінде кітаппен бөлісу мәзірін ашу мүмкін болмады"],
  "не удалось подготовить zip. проверьте свободное место на устройстве": ["Could not prepare the ZIP file. Check free space on the device", "ZIP файлын дайындау мүмкін болмады. Құрылғыдағы бос орынды тексеріңіз"],
  "для этой книги доступна обычная отправка файла": ["This book can be shared as a regular file", "Бұл кітапты кәдімгі файл ретінде бөлісуге болады"],
  "приглашение не относится к подключённому серверу": ["The invitation does not belong to the connected server", "Шақыру қосылған серверге тиесілі емес"],
  "не удалось подготовить приглашение": ["Could not prepare the invitation", "Шақыруды дайындау мүмкін болмады"],
  "соединение для передачи книги прервалось.": ["The book transfer connection was interrupted.", "Кітапты тасымалдау байланысы үзілді."],
  "приглашение передачи недействительно или истекло": ["The transfer invitation is invalid or has expired", "Тасымалдау шақыруы жарамсыз немесе мерзімі аяқталған"],
  "на устройстве уже идёт передача книги": ["A book transfer is already in progress", "Құрылғыда кітап тасымалданып жатыр"],
  "не удалось проверить ключ устройства из приглашения": ["Could not verify the device key from the invitation", "Шақырудағы құрылғы кілтін тексеру мүмкін болмады"],
  "для передачи выберите отправителя и получателя": ["Choose a sender and a receiver for the transfer", "Тасымалдау үшін жіберуші мен алушыны таңдаңыз"],
  "получены неверные данные передачи": ["Invalid transfer data received", "Тасымалдаудың жарамсыз деректері алынды"],
  "получатель не принял книгу": ["The recipient did not accept the book", "Алушы кітапты қабылдамады"],
  "не удалось сохранить книгу на устройстве получателя": ["Could not save the book on the recipient's device", "Кітапты алушының құрылғысында сақтау мүмкін болмады"],
  "контрольная сумма полученной книги не совпала": ["The received book checksum did not match", "Алынған кітаптың бақылау сомасы сәйкес келмеді"],
  "соединение для передачи книги прервалось или не установлено": ["The book transfer connection was interrupted or could not be established", "Кітапты тасымалдау байланысы үзілді немесе орнатылмады"],
  "книга ещё не сохранена на устройстве или превышает предел размера": ["The book is not saved on this device or exceeds the size limit", "Кітап құрылғыда сақталмаған немесе өлшем шегінен асып кеткен"],
  "время ожидания истекло. начните передачу заново.": ["The transfer timed out. Start it again.", "Тасымалдаудың күту уақыты аяқталды. Оны қайта бастаңыз."],
  "не удалось передать книгу. проверьте локальную сеть и свободное место на устройстве.": ["Could not transfer the book. Check the local network and free space on the device.", "Кітапты тасымалдау мүмкін болмады. Жергілікті желі мен құрылғыдағы бос орынды тексеріңіз."],
};

const apiErrorWrappers = [
  ["не удалось установить модель. ", "Could not install the model. ", "Модельді орнату мүмкін болмады. "],
  ["не удалось проверить сохранённую аудиокнигу: ", "Could not verify the saved audiobook: ", "Сақталған аудиокітапты тексеру мүмкін болмады: "],
  ["не удалось загрузить локальную модель phonon (", "Could not load the local Phonon model (", "Жергілікті Phonon моделін жүктеу мүмкін болмады ("],
  ["голос «диктор» недоступен в комплекте модели (", "The Narrator voice is unavailable in the model package (", "Модель жинағында Баяндаушы дауысы қолжетімсіз ("],
  ["ошибка локального синтеза phonon (", "Local Phonon synthesis failed (", "Жергілікті Phonon синтезі сәтсіз аяқталды ("],
];

function knownAPIErrorDetail(detail, tr) {
  const normalized = detail.toLowerCase();
  const catalogStatus = /^каталог вернул HTTP ([1-5]\d{2})$/.exec(detail);
  if (catalogStatus) return tr(detail, `The catalog returned HTTP ${catalogStatus[1]}`, `Каталог HTTP ${catalogStatus[1]} жауабын қайтарды`);
  const modelStatus = /^источник модели вернул http ([1-5]\d{2})$/.exec(normalized);
  if (modelStatus) return tr(detail, `The model source returned HTTP ${modelStatus[1]}`, `Модель көзі HTTP ${modelStatus[1]} жауабын қайтарды`);
  const exact = Object.prototype.hasOwnProperty.call(apiErrorDetails, normalized) && apiErrorDetails[normalized];
  return exact ? tr(detail, ...exact) : "";
}

export function localizeAPIError(value, tr) {
  const detail = String(value?.error || "");
  if (typeof value?.error_en === "string" && value.error_en && typeof value?.error_kk === "string" && value.error_kk)
    return tr(detail, value.error_en, value.error_kk);
  const known = knownAPIErrorDetail(detail, tr);
  if (known) return known;
  const wrapper = apiErrorWrappers.find(([prefix]) => detail.toLowerCase().startsWith(prefix));
  if (wrapper) {
    const [prefix, en, kk] = wrapper;
    const cause = detail.slice(prefix.length);
    const translated = knownAPIErrorDetail(cause, tr) || cause;
    return tr(detail, en + translated, kk + translated);
  }
  const normalized = detail.toLowerCase();
  if (value?.code === "mobile_server") {
    const separator = detail.indexOf(": ");
    if (separator >= 0) {
      const prefix = normalized.slice(0, separator);
      const labels = {
        "не удалось запустить мобильный сервер": ["Could not start the mobile server", "Мобильді серверді іске қосу мүмкін болмады"],
        "ключ мобильного доступа": ["Mobile access key", "Мобильді кіру кілті"],
        "защищённый вход недоступен": ["Secure sign-in is unavailable", "Қорғалған кіру қолжетімсіз"],
        "мобильный сервер остановлен": ["The mobile server stopped", "Мобильді сервер тоқтады"],
        "не удалось отозвать сохранённый токен": ["Could not revoke the saved token", "Сақталған токенді кері қайтару мүмкін болмады"],
      }[prefix];
      if (Array.isArray(labels)) return tr(detail, labels[0] + detail.slice(separator), labels[1] + detail.slice(separator));
    }
  }
  const label = Object.prototype.hasOwnProperty.call(apiErrorLabels, value?.code) && apiErrorLabels[value.code];
  if (!label) return detail;
  const [en, kk] = label;
  // Preserve unexpected server details; a typed summary alone can hide the recovery instructions.
  return tr(detail, detail === en ? en : `${en} · ${detail}`, detail === kk ? kk : `${kk} · ${detail}`);
}

export function apiResponseError(response, value, tr) {
  const detail = String(value?.error || `${response.status}: ${typeof value === "string" ? value.slice(0, 220) : response.statusText}`);
  const error = new Error(localizeAPIError({ code: value?.code, error: detail, error_en: value?.error_en, error_kk: value?.error_kk }, tr));
  error.detail = detail;
  error.code = value?.code;
  error.status = response.status;
  return error;
}

export function clamp(value, min, max) {
  return Math.min(max, Math.max(min, Number(value) || 0));
}
export async function withRequestTimeout(milliseconds, request) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), milliseconds);
  try {
    return await request(controller.signal);
  } finally {
    clearTimeout(timer);
  }
}
// Смещения API измеряются Unicode-кодами, а DOM использует кодовые единицы UTF-16.
export function runeLength(text) {
  let count = 0;
  for (const character of String(text || "")) count++;
  return count;
}
export function utf16Offset(text, offset) {
  let units = 0,
    runes = 0;
  for (const character of String(text || "")) {
    if (runes++ >= offset) break;
    units += character.length;
  }
  return units;
}
export function queryString(filters, page = true) {
  const out = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) {
    if (!page && ["limit", "offset"].includes(key)) continue;
    if (Array.isArray(value))
      value.forEach((v) => {
        if (v !== "" && v != null) out.append(key, String(v));
      });
    else if (value !== null && value !== undefined && (value !== "" || key === "series_author"))
      out.set(key, String(value));
  }
  return out.toString();
}
export function parseQuery(query) {
  const out = {};
  for (const [key, value] of new URLSearchParams(query)) {
    if (["language", "format", "genre"].includes(key)) {
      (out[key] ??= []).push(value);
    } else out[key] = value;
  }
  return out;
}
export function getPath(object, path) {
  return path.split(".").reduce((o, key) => o?.[key], object);
}
export function setPath(object, path, value) {
  const keys = path.split(".");
  if (keys.some((k) => ["__proto__", "prototype", "constructor"].includes(k)))
    throw new Error("Недопустимый путь настройки");
  let target = object;
  keys.slice(0, -1).forEach((k) => {
    target = target[k] ??= {};
  });
  target[keys.at(-1)] = value;
  return object;
}
export function bookTitle(book) {
  return book?.metadata?.title || "—";
}
export function bookAuthors(book) {
  return (book?.metadata?.authors || []).join(", ");
}
export function progress(book) {
  return Math.round(clamp(book?.state?.position?.fraction, 0, 1) * 100);
}
export function fileSize(bytes) {
  const n = Number(bytes) || 0;
  if (n < 1024) return `${n} B`;
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1048576).toFixed(1)} MB`;
}
export function hasCapability(session, name) {
  const caps = session?.capabilities;
  if (Array.isArray(caps)) return caps.includes(name);
  return !!caps?.[name];
}
export function safeURL(value) {
  try {
    const u = new URL(value, globalThis.location?.origin || "http://localhost");
    return ["http:", "https:"].includes(u.protocol) ? u.href : "";
  } catch {
    return "";
  }
}
export function annotationPosition(position = {}) {
  return {
    content_id: position.content_id || "",
    chapter: Math.max(0, Number(position.chapter) || 0),
    block: Math.max(0, Number(position.block) || 0),
    offset: Math.max(0, Number(position.offset) || 0),
    page: Math.max(0, Number(position.page) || 0),
    fraction: clamp(position.fraction, 0, 1),
    quote: String(position.quote || ""),
    ...(position.region ? { region: position.region } : {}),
    ...(position.ink ? { ink: position.ink } : {}),
  };
}
export function defaultConfig() {
  return {
    version: 1,
    appearance: {
      theme: "graphite",
      accent: "blue",
      density: "comfortable",
      ui_scale: 1,
      language: "system",
      reduce_motion: false,
    },
    library: {
      languages: [],
      start_screen: "library",
      home_sections: ["reading", "recent", "collections"],
      pinned_shelves: [],
      hide_stats: false,
      show_deleted: false,
      show_missing: true,
      view: "list",
      page_size: 60,
      genre_mapping: {},
    },
    reader: {
      font_family: "Georgia",
      font_size: 22,
      line_height: 1.7,
      width: 780,
      full_width: false,
      alignment: "left",
      theme: "system",
      flow: "scroll",
      pdf_dpi: 120,
      remember_position: true,
    },
    indexing: {
      workers: 2,
      batch_size: 512,
      enrich_on_import: false,
      extract_visible_covers: true,
      watch_interval_seconds: 0,
    },
    storage: {
      cache_mb: 512,
      max_book_mb: 128,
      max_resource_mb: 16,
      max_open_documents: 3,
    },
    pdf: {
      text_command: "pdftotext",
      info_command: "pdfinfo",
      render_command: "pdftoppm",
      timeout_seconds: 45,
    },
    network: {
      timeout_seconds: 30,
      max_download_mb: 128,
      allow_remote_metadata: false,
    },
    server: { address: "127.0.0.1:7410" },
    sources: [],
  };
}
