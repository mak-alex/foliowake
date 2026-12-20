package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"time"

	"libreshelf-android/internal/platformandroid"
)

type nearbyJobView struct {
	ID           string `json:"id"`
	Phase        string `json:"phase"`
	Sending      bool   `json:"sending"`
	SourceBookID string `json:"source_book_id,omitempty"`
	Title        string `json:"title,omitempty"`
	Format       string `json:"format,omitempty"`
	QR           string `json:"qr,omitempty"`
	Link         string `json:"link,omitempty"`
	Bytes        int64  `json:"bytes"`
	Total        int64  `json:"total,omitempty"`
	BookID       string `json:"book_id,omitempty"`
	Duplicate    bool   `json:"duplicate,omitempty"`
	Error        string `json:"error,omitempty"`
}

type nearbyJob struct {
	view     nearbyJobView
	cancel   context.CancelFunc
	decision chan bool
	done     chan struct{}
}

type nearbyJobState struct {
	mu       sync.Mutex
	current  *nearbyJob
	incoming *nearbyBookInvite
}

// storeInvitation не запускает передачу до явного подключения из её диалога.
func (s *nearbyJobState) storeInvitation(raw string, now time.Time) (string, error) {
	invite, err := parseNearbyBookInvite(raw, now)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil && s.current.view.active() {
		return "", errNearbyBusy
	}
	s.incoming = &invite
	if invite.role == nearbySend {
		return "receive", nil
	}
	return "send", nil
}

func (s *nearbyJobState) invitation(sending bool, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.incoming == nil {
		return ""
	}
	if !now.Before(s.incoming.expires) {
		s.incoming = nil
		return ""
	}
	if sending == (s.incoming.role == nearbySend) {
		return ""
	}
	return s.incoming.link()
}

func (s *nearbyJobState) snapshot() *nearbyJobView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	view := s.current.view
	return &view
}

func (s *nearbyJobState) wait() {
	s.mu.Lock()
	job := s.current
	s.mu.Unlock()
	if job != nil {
		<-job.done
	}
}

func (v nearbyJobView) active() bool {
	return v.Phase != "done" && v.Phase != "cancelled" && v.Phase != "failed"
}

func nearbyAddresses(ctx context.Context) []netip.Addr {
	var prefixes []string
	if runtime.GOOS == "android" {
		// Android запрещает приложению перечислять адреса через netlink.
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		prefixes, _ = platformandroid.LANPrefixes(ctx)
	} else {
		addresses, _ := net.InterfaceAddrs()
		for _, address := range addresses {
			prefixes = append(prefixes, address.String())
		}
	}
	return nearbyIPv4Addresses(prefixes)
}

func nearbyIPv4Addresses(prefixes []string) []netip.Addr {
	result := []netip.Addr{}
	for _, item := range prefixes {
		prefix, err := netip.ParsePrefix(item)
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			result = append(result, prefix.Addr())
		}
	}
	slices.SortFunc(result, netip.Addr.Compare)
	return slices.Compact(result)
}

func (s *readerSession) startNearbyJob(bookID string, address netip.Addr, invite string) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	view := nearbyJobView{ID: rand.Text(), Phase: "starting", Sending: bookID != "", SourceBookID: bookID}
	if view.Sending {
		if !validBookID(bookID) {
			return errNearbyNotLocal
		}
		item, file, _ := s.local.bookFileForSharing(bookID)
		if file == "" || item.Bytes <= 0 || item.Bytes > offlineBookBytes {
			return errNearbyNotLocal
		}
		view.Title, view.Format, view.Total = item.Record.Metadata.Title, item.Record.Format, item.Bytes
	}
	if invite != "" {
		if err := validateNearbyRole(invite, view.Sending); err != nil {
			return err
		}
	}
	state := &s.nearbyJobs
	state.mu.Lock()
	if err := s.ctx.Err(); err != nil {
		state.mu.Unlock()
		return err
	}
	if state.current != nil && state.current.view.active() {
		state.mu.Unlock()
		return errNearbyBusy
	}
	ctx, cancel := context.WithCancel(s.ctx)
	job := &nearbyJob{view: view, cancel: cancel, decision: make(chan bool, 1), done: make(chan struct{})}
	state.current = job
	state.incoming = nil
	state.mu.Unlock()
	go s.runNearbyJob(ctx, job, bookID, address, invite)
	return nil
}

func validateNearbyRole(link string, sending bool) error {
	invite, err := parseNearbyBookInvite(link, time.Now())
	if err != nil {
		return err
	}
	if sending == (invite.role == nearbySend) {
		return errNearbyRole
	}
	return nil
}

func (s *readerSession) runNearbyJob(ctx context.Context, job *nearbyJob, bookID string, address netip.Addr, invite string) {
	defer close(job.done)
	defer job.cancel()
	state := &s.nearbyJobs
	update := func(change func(*nearbyJobView)) {
		state.mu.Lock()
		defer state.mu.Unlock()
		if state.current == job && job.view.Phase != "stopping" {
			change(&job.view)
		}
	}
	action := nearbyBookAction{SendBookID: bookID, Offered: func() {
		update(func(view *nearbyJobView) {
			view.Phase, view.QR, view.Link = "awaiting_consent", "", ""
		})
	}, Progress: func(progress nearbyBookProgress) {
		update(func(view *nearbyJobView) {
			view.QR, view.Link = "", ""
			view.Phase, view.Bytes, view.Total = "transferring", progress.Acknowledged, progress.Total
			if progress.Saving {
				view.Phase = "saving"
			}
		})
	}}
	if bookID == "" {
		action.Accept = func(ctx context.Context, offer nearbyBookOffer) bool {
			update(func(view *nearbyJobView) {
				view.QR, view.Link = "", ""
				view.Phase, view.Title, view.Format, view.Total = "offered", offer.Title, offer.Format, offer.Size
			})
			select {
			case accepted := <-job.decision:
				return accepted
			case <-ctx.Done():
				return false
			}
		}
	}
	var outcome nearbyBookOutcome
	if invite == "" {
		link, done, err := s.hostBookTransfer(ctx, address, action)
		if err != nil {
			outcome.Err = err
		} else {
			qr, err := shareQRImage(link)
			if err == nil {
				update(func(view *nearbyJobView) {
					if view.Phase == "starting" {
						view.Phase, view.QR, view.Link = "waiting", qr, link
					}
				})
			} else {
				job.cancel()
			}
			outcome = <-done
			if err != nil {
				outcome.Err = errors.New("не удалось создать QR-код передачи")
			}
		}
	} else {
		outcome.Result, outcome.Err = s.joinBookTransfer(ctx, invite, action)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	job.view.QR, job.view.Link = "", ""
	job.view.BookID, job.view.Duplicate = outcome.Result.BookID, outcome.Result.Duplicate
	switch {
	case outcome.Result.BookID != "" && outcome.Err != nil:
		job.view.Phase = "done"
		job.view.Error = "Книга сохранена. Отправитель мог не получить подтверждение."
	case outcome.Err == nil:
		job.view.Phase = "done"
	case errors.Is(outcome.Err, context.Canceled):
		job.view.Phase = "cancelled"
	default:
		job.view.Phase, job.view.Error = "failed", nearbyJobError(outcome.Err)
	}
}

func nearbyJobError(err error) string {
	for _, known := range []error{errNearbyInvite, errNearbyBusy, errNearbyTrust, errNearbyRole, errNearbyProtocol,
		errNearbyDeclined, errNearbySave, errNearbyHash, errNearbyConnection, errNearbyNotLocal} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Время ожидания истекло. Начните передачу заново."
	}
	return "Не удалось передать книгу. Проверьте локальную сеть и свободное место на устройстве."
}

func (language androidLanguage) nearbyJobMessage(err error) string {
	detail := nearbyJobError(err)
	tr := language.tr
	switch detail {
	case errNearbyInvite.Error():
		return tr(detail, "The transfer invitation is invalid or has expired", "Тасымалдау шақыруы жарамсыз немесе мерзімі аяқталған")
	case errNearbyBusy.Error():
		return tr(detail, "A book transfer is already in progress", "Құрылғыда кітап тасымалданып жатыр")
	case errNearbyTrust.Error():
		return tr(detail, "Could not verify the device key from the invitation", "Шақырудағы құрылғы кілтін тексеру мүмкін болмады")
	case errNearbyRole.Error():
		return tr(detail, "Choose a sender and a receiver for the transfer", "Тасымалдау үшін жіберуші мен алушыны таңдаңыз")
	case errNearbyProtocol.Error():
		return tr(detail, "Invalid transfer data received", "Тасымалдаудың жарамсыз деректері алынды")
	case errNearbyDeclined.Error():
		return tr(detail, "The recipient did not accept the book", "Алушы кітапты қабылдамады")
	case errNearbySave.Error():
		return tr(detail, "Could not save the book on the recipient's device", "Кітапты алушының құрылғысында сақтау мүмкін болмады")
	case errNearbyHash.Error():
		return tr(detail, "The received book checksum did not match", "Алынған кітаптың бақылау сомасы сәйкес келмеді")
	case errNearbyConnection.Error():
		return tr(detail, "The book transfer connection was interrupted or could not be established", "Кітапты тасымалдау байланысы үзілді немесе орнатылмады")
	case errNearbyNotLocal.Error():
		return tr(detail, "The book is not saved on this device or exceeds the size limit", "Кітап құрылғыда сақталмаған немесе өлшем шегінен асып кеткен")
	case "Время ожидания истекло. Начните передачу заново.":
		return tr(detail, "The transfer timed out. Start it again.", "Тасымалдаудың күту уақыты аяқталды. Оны қайта бастаңыз.")
	default:
		return tr(detail, "Could not transfer the book. Check the local network and free space on the device.", "Кітапты тасымалдау мүмкін болмады. Жергілікті желі мен құрылғыдағы бос орынды тексеріңіз.")
	}
}

func (s *nearbyJobState) control(id, action string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.current
	if job == nil || job.view.ID != id || !job.view.active() || job.view.Phase == "stopping" {
		return false
	}
	if action == "cancel" {
		job.view.Phase, job.view.QR, job.view.Link = "stopping", "", ""
		job.cancel()
		return true
	}
	if job.view.Phase != "offered" {
		return false
	}
	job.view.Phase = "starting"
	job.decision <- action == "accept"
	return true
}

func (s *readerSession) nearbyHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		response := struct {
			Addresses  []netip.Addr `json:"addresses"`
			Invitation string       `json:"invitation,omitempty"`
		}{Addresses: nearbyAddresses(r.Context())}
		if clients := r.Header.Values("X-LibreShelf-Client"); len(clients) == 1 && clients[0] == "android" {
			if bookID, ok := nearbyScanBook(r.URL.RawQuery); ok {
				response.Invitation = s.nearbyJobs.invitation(bookID != "", time.Now())
			}
		}
		offlineJSON(w, http.StatusOK, response)
		return
	}
	if clients := r.Header.Values("X-LibreShelf-Client"); len(clients) != 1 || clients[0] != "android" {
		offlineError(w, http.StatusForbidden, "invalid_client", "Передача доступна только в Foliowake")
		return
	}
	var input struct {
		Action  string `json:"action"`
		Book    string `json:"book,omitempty"`
		Address string `json:"address,omitempty"`
		Link    string `json:"link,omitempty"`
		Job     string `json:"job,omitempty"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if r.URL.RawQuery != "" || decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		offlineError(w, http.StatusBadRequest, "invalid_request", "Неверная команда передачи")
		return
	}
	var err error
	switch {
	case input.Action == "host" && input.Link == "" && input.Job == "":
		address, parseErr := netip.ParseAddr(input.Address)
		if parseErr != nil || !slices.Contains(nearbyAddresses(r.Context()), address) {
			offlineError(w, http.StatusBadRequest, "nearby_address", "Подключитесь к локальной сети и выберите её адрес")
			return
		}
		err = s.startNearbyJob(input.Book, address, "")
	case input.Action == "join" && input.Address == "" && input.Job == "" && input.Link != "":
		err = s.startNearbyJob(input.Book, netip.Addr{}, input.Link)
	case (input.Action == "accept" || input.Action == "decline" || input.Action == "cancel") &&
		input.Book == "" && input.Address == "" && input.Link == "":
		if !s.nearbyJobs.control(input.Job, input.Action) {
			offlineError(w, http.StatusConflict, "nearby_job", "Состояние передачи изменилось")
			return
		}
	default:
		offlineError(w, http.StatusBadRequest, "invalid_request", "Неверная команда передачи")
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errNearbyBusy) {
			status = http.StatusConflict
		}
		offlineError(w, status, "nearby_transfer", nearbyJobError(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
