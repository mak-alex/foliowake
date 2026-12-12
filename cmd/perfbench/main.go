// Command perfbench измеряет настоящий импорт INPX в SQLite при параллельном интерактивном поиске.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/inpx"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type observedProvider struct {
	inner   source.Provider
	start   time.Time
	count   atomic.Int64
	deleted atomic.Int64
	firstNS atomic.Int64
}

func (p *observedProvider) Kind() string { return "inpx" }
func (p *observedProvider) Scan(ctx context.Context, def source.Definition, yield func(source.Entry) error) error {
	return p.inner.Scan(ctx, def, func(entry source.Entry) error {
		p.count.Add(1)
		p.firstNS.CompareAndSwap(0, time.Since(p.start).Nanoseconds())
		if entry.IndexDeleted {
			p.deleted.Add(1)
		}
		return yield(entry)
	})
}

type queryStats struct {
	mu                     sync.Mutex
	start                  time.Time
	durations              []int64
	requests               int64
	errors                 int64
	cancelled              int64
	firstMS                float64
	firstNonemptyAfterMS   float64
	firstNonemptyLatencyMS float64
	firstNonempty          bool
	errorExamples          []string
}

type latencyReport struct {
	Requests               int64    `json:"requests"`
	CompletedSamples       int      `json:"completed_samples"`
	SamplesDropped         int64    `json:"samples_dropped"`
	Errors                 int64    `json:"errors"`
	CancelledAtEnd         int64    `json:"cancelled_at_end"`
	ErrorExamples          []string `json:"error_examples,omitempty"`
	MinMS                  float64  `json:"min_ms"`
	P50MS                  float64  `json:"p50_ms"`
	P95MS                  float64  `json:"p95_ms"`
	P99MS                  float64  `json:"p99_ms"`
	MaxMS                  float64  `json:"max_ms"`
	MeanMS                 float64  `json:"mean_ms"`
	FirstQueryMS           float64  `json:"first_query_ms"`
	FirstNonemptyAfterMS   float64  `json:"first_nonempty_result_after_ms"`
	FirstNonemptyLatencyMS float64  `json:"first_nonempty_result_latency_ms"`
	FirstNonemptyObserved  bool     `json:"first_nonempty_result_observed"`
}

func (s *queryStats) add(duration time.Duration, total int64, err error, stopErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stopErr != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		s.cancelled++
		return
	}
	s.requests++
	if s.requests == 1 {
		s.firstMS = float64(duration) / float64(time.Millisecond)
	}
	if len(s.durations) < 200000 {
		s.durations = append(s.durations, duration.Nanoseconds())
	}
	if err != nil {
		s.errors++
		if len(s.errorExamples) < 8 {
			s.errorExamples = append(s.errorExamples, err.Error())
		}
	}
	if err == nil && total > 0 && !s.firstNonempty {
		s.firstNonempty = true
		s.firstNonemptyAfterMS = float64(time.Since(s.start)) / float64(time.Millisecond)
		s.firstNonemptyLatencyMS = float64(duration) / float64(time.Millisecond)
	}
}

func (s *queryStats) report() latencyReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := latencyReport{Requests: s.requests, CompletedSamples: len(s.durations), SamplesDropped: s.requests - int64(len(s.durations)), Errors: s.errors, CancelledAtEnd: s.cancelled, ErrorExamples: s.errorExamples, FirstQueryMS: s.firstMS, FirstNonemptyAfterMS: s.firstNonemptyAfterMS, FirstNonemptyLatencyMS: s.firstNonemptyLatencyMS, FirstNonemptyObserved: s.firstNonempty}
	if len(s.durations) == 0 {
		return r
	}
	values := append([]int64(nil), s.durations...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	quantile := func(p float64) float64 {
		n := int(math.Ceil(float64(len(values))*p)) - 1
		if n < 0 {
			n = 0
		}
		return float64(values[n]) / float64(time.Millisecond)
	}
	r.MinMS = float64(values[0]) / float64(time.Millisecond)
	r.MaxMS = float64(values[len(values)-1]) / float64(time.Millisecond)
	r.P50MS = quantile(.50)
	r.P95MS = quantile(.95)
	r.P99MS = quantile(.99)
	var sum float64
	for _, n := range values {
		sum += float64(n)
	}
	r.MeanMS = sum / float64(len(values)) / float64(time.Millisecond)
	return r
}

func queryWorker(ctx context.Context, store *catalog.Store, queries []string, worker int, interval, timeLimit time.Duration, stats *queryStats, perQuery map[string]*queryStats, wg *sync.WaitGroup) {
	defer wg.Done()
	n := worker
	for {
		if ctx.Err() != nil {
			return
		}
		requestCtx, cancel := context.WithTimeout(ctx, timeLimit)
		start := time.Now()
		query := queries[n%len(queries)]
		page, err := store.Search(requestCtx, catalog.Query{Q: query, Limit: 60, IncludeDeleted: false})
		duration := time.Since(start)
		cancel()
		stats.add(duration, page.Total, err, ctx.Err())
		perQuery[query].add(duration, page.Total, err, ctx.Err())
		n++
		if interval > 0 {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

type memoryReport struct {
	IntervalMS          int    `json:"sample_interval_ms"`
	Samples             int    `json:"samples"`
	PeakHeapAllocBytes  uint64 `json:"sampled_peak_heap_alloc_bytes"`
	PeakHeapSysBytes    uint64 `json:"sampled_peak_heap_sys_bytes"`
	PeakRSSBytes        uint64 `json:"sampled_peak_rss_bytes"`
	RSSAvailable        bool   `json:"rss_available"`
	PeakGoroutines      int    `json:"sampled_peak_goroutines"`
	TotalAllocatedBytes uint64 `json:"total_allocated_bytes"`
	GCCycles            uint32 `json:"gc_cycles"`
}

func sampleMemory(ctx context.Context, start runtime.MemStats, result *memoryReport, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	sample := func() {
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		result.Samples++
		result.PeakHeapAllocBytes = max(result.PeakHeapAllocBytes, stats.HeapAlloc)
		result.PeakHeapSysBytes = max(result.PeakHeapSysBytes, stats.HeapSys)
		result.TotalAllocatedBytes = stats.TotalAlloc - start.TotalAlloc
		result.GCCycles = stats.NumGC - start.NumGC
		result.PeakGoroutines = max(result.PeakGoroutines, runtime.NumGoroutine())
		if rss, ok := residentBytes(); ok {
			result.RSSAvailable = true
			result.PeakRSSBytes = max(result.PeakRSSBytes, rss)
		}
	}
	sample()
	for {
		select {
		case <-ctx.Done():
			sample()
			return
		case <-ticker.C:
			sample()
		}
	}
}

func residentBytes() (uint64, bool) {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0, false
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return pages * uint64(os.Getpagesize()), true
}

type report struct {
	Version                string                   `json:"benchmark_version"`
	StartedAt              string                   `json:"started_at_utc"`
	Status                 string                   `json:"status"`
	Error                  string                   `json:"error,omitempty"`
	InputName              string                   `json:"input_name"`
	InputBytes             int64                    `json:"input_bytes"`
	DataDir                string                   `json:"data_directory"`
	GoVersion              string                   `json:"go_version"`
	OS                     string                   `json:"os"`
	Architecture           string                   `json:"architecture"`
	CPUs                   int                      `json:"logical_cpus"`
	GOMAXPROCS             int                      `json:"gomaxprocs"`
	SearchWorkers          int                      `json:"search_workers"`
	SearchIntervalMS       float64                  `json:"search_interval_ms"`
	QueryTimeoutMS         float64                  `json:"query_timeout_ms"`
	Queries                []string                 `json:"queries"`
	BatchSize              int                      `json:"batch_size"`
	RecordsObserved        int64                    `json:"records_observed"`
	DeletedObserved        int64                    `json:"deleted_observed"`
	RecordsStored          int64                    `json:"records_stored"`
	MissingOnRunner        int64                    `json:"files_missing_on_runner"`
	FirstEntryMS           float64                  `json:"first_entry_ms"`
	ImportMS               float64                  `json:"import_ms"`
	RecordsPerSecond       float64                  `json:"records_per_second"`
	UnchangedRescanMS      float64                  `json:"unchanged_rescan_ms"`
	UnchangedRecordsParsed int64                    `json:"unchanged_rescan_records_parsed"`
	DatabaseBytes          int64                    `json:"database_bytes_after_close"`
	WALBytes               int64                    `json:"wal_bytes_after_close"`
	Memory                 memoryReport             `json:"memory_during_import"`
	Search                 latencyReport            `json:"concurrent_search"`
	SearchByQuery          map[string]latencyReport `json:"concurrent_search_by_query"`
	Scope                  string                   `json:"scope"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("perfbench", flag.ContinueOnError)
	flags.SetOutput(stderr)
	input := flags.String("inpx", "", "Путь пользовательского INPX; файлы книг не изменяются")
	data := flags.String("data", "", "Отдельный новый каталог результатов и SQLite")
	workers := flags.Int("search-workers", 2, "Число параллельных исполнителей поиска")
	interval := flags.Duration("search-interval", 100*time.Millisecond, "Пауза между запросами одного исполнителя")
	queryTimeout := flags.Duration("query-timeout", 15*time.Second, "Предел одного запроса каталога")
	queryText := flags.String("queries", ",мир,история,программирование,фантастика,love", "Запросы через запятую; пустой запрос означает первую страницу")
	batch := flags.Int("batch", 512, "Размер транзакции импорта")
	timeout := flags.Duration("timeout", 15*time.Minute, "Предел продолжительности измерения")
	progress := flags.Bool("progress", true, "Показывать прогресс в stderr каждые пять секунд")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *input == "" || *data == "" {
		return errors.New("обязательны --inpx и --data")
	}
	if *workers < 0 || *workers > 16 || *batch < 32 || *batch > 4096 || *interval < 0 || *queryTimeout <= 0 || *timeout <= 0 {
		return errors.New("недопустимые ограничения измерения")
	}
	inputPath, err := filepath.Abs(*input)
	if err != nil {
		return err
	}
	dataDir, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	dbPath := filepath.Join(dataDir, "catalog.sqlite")
	if _, err := os.Stat(dbPath); err == nil {
		return errors.New("в --data уже существует catalog.sqlite; выберите новый каталог")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fileInfo, err := os.Stat(inputPath)
	if err != nil {
		return err
	}
	if !fileInfo.Mode().IsRegular() {
		return errors.New("--inpx должен указывать обычный файл")
	}
	ctx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignal()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	app, err := service.New(ctx, service.Options{DataDir: dataDir})
	if err != nil {
		return err
	}
	defer app.Close()
	settings := app.Config()
	settings.Indexing.BatchSize = *batch
	settings.Indexing.EnrichOnImport = false
	if err := app.SaveSettings(settings); err != nil {
		return err
	}
	def := source.Definition{ID: "benchmark-inpx", Kind: "inpx", Name: "Измерение INPX", Path: inputPath, Enabled: true}
	if _, err := app.SaveSource(def); err != nil {
		return err
	}
	queries := strings.Split(*queryText, ",")
	start := time.Now()
	observed := &observedProvider{inner: inpx.New(), start: start}
	app.Sources = source.NewRegistry(observed)
	result := report{Version: "1", StartedAt: start.UTC().Format(time.RFC3339Nano), InputName: filepath.Base(inputPath), InputBytes: fileInfo.Size(), DataDir: dataDir, GoVersion: runtime.Version(), OS: runtime.GOOS, Architecture: runtime.GOARCH, CPUs: runtime.NumCPU(), GOMAXPROCS: runtime.GOMAXPROCS(0), SearchWorkers: *workers, SearchIntervalMS: float64(*interval) / float64(time.Millisecond), QueryTimeoutMS: float64(*queryTimeout) / float64(time.Millisecond), Queries: queries, BatchSize: *batch, Scope: "INPX → SQLite/FTS → проверка каталогов ZIP; параллельные запросы каталога; тексты и обложки книг не извлекаются. Отсутствие ZIP относится только к окружению измерения."}
	var initial runtime.MemStats
	runtime.ReadMemStats(&initial)
	result.Memory.IntervalMS = 200
	memoryCtx, stopMemory := context.WithCancel(context.Background())
	memoryDone := make(chan struct{})
	go sampleMemory(memoryCtx, initial, &result.Memory, memoryDone)
	searchCtx, stopSearch := context.WithCancel(ctx)
	searchStats := &queryStats{start: start}
	perQuery := make(map[string]*queryStats, len(queries))
	for _, query := range queries {
		perQuery[query] = &queryStats{start: start}
	}
	var searchWG sync.WaitGroup
	for i := 0; i < *workers; i++ {
		searchWG.Add(1)
		go queryWorker(searchCtx, app.Catalog, queries, i, *interval, *queryTimeout, searchStats, perQuery, &searchWG)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		stopSearch()
		searchWG.Wait()
		stopMemory()
		<-memoryDone
		return err
	}
	progressCtx, stopProgress := context.WithCancel(context.Background())
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-progressCtx.Done():
				return
			case <-ticker.C:
				if *progress {
					if snapshot, err := app.Jobs.Get(job.ID); err == nil {
						fmt.Fprintf(stderr, "%s: %d / %d, прошло %.1f с\n", snapshot.Phase, snapshot.Processed, snapshot.Total, time.Since(start).Seconds())
					}
				}
			}
		}
	}()
	finished, waitErr := app.Jobs.Wait(ctx, job.ID)
	elapsed := time.Since(start)
	stopProgress()
	<-progressDone
	stopSearch()
	searchWG.Wait()
	stopMemory()
	<-memoryDone
	result.ImportMS = float64(elapsed) / float64(time.Millisecond)
	result.RecordsObserved = observed.count.Load()
	result.DeletedObserved = observed.deleted.Load()
	result.FirstEntryMS = float64(observed.firstNS.Load()) / float64(time.Millisecond)
	result.Search = searchStats.report()
	result.SearchByQuery = make(map[string]latencyReport, len(perQuery))
	for query, stats := range perQuery {
		result.SearchByQuery[query] = stats.report()
	}
	result.Status = finished.State
	if waitErr != nil {
		result.Error = waitErr.Error()
	} else if finished.Error != "" {
		result.Error = finished.Error
	}
	statsCtx, stopStats := context.WithTimeout(context.Background(), 30*time.Second)
	stats, statsErr := app.Catalog.Stats(statsCtx)
	stopStats()
	if statsErr == nil {
		result.RecordsStored = stats.Books
		result.MissingOnRunner = stats.Missing
		result.RecordsPerSecond = float64(stats.Books) / elapsed.Seconds()
	} else if result.Error == "" {
		result.Error = statsErr.Error()
	}
	if finished.State == "completed" && ctx.Err() == nil {
		before := observed.count.Load()
		againStart := time.Now()
		again, againErr := app.ScanSource(def.ID)
		if againErr == nil {
			againFinished, e := app.Jobs.Wait(ctx, again.ID)
			againErr = e
			if againErr == nil && againFinished.State != "completed" {
				againErr = errors.New(againFinished.Error)
			}
		}
		result.UnchangedRescanMS = float64(time.Since(againStart)) / float64(time.Millisecond)
		result.UnchangedRecordsParsed = observed.count.Load() - before
		if againErr != nil && result.Error == "" {
			result.Error = "повторный проход: " + againErr.Error()
		}
	}
	if err := app.Close(); err != nil && result.Error == "" {
		result.Error = err.Error()
	}
	if st, err := os.Stat(dbPath); err == nil {
		result.DatabaseBytes = st.Size()
	}
	if st, err := os.Stat(dbPath + "-wal"); err == nil {
		result.WALBytes = st.Size()
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return err
	}
	if result.Error != "" {
		return errors.New(result.Error)
	}
	if result.Status != "completed" {
		return fmt.Errorf("измерение завершено в состоянии %s", result.Status)
	}
	return nil
}
