package agent

import (
	"clankerv2/data"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestPersistentExecutorValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  data.ModelConfig
	}{
		{name: "unmanaged", cfg: data.ModelConfig{ID: "p", Persistent: true, Port: 18080}},
		{name: "missing port", cfg: data.ModelConfig{ID: "p", Persistent: true, Managed: true, Command: "true"}},
		{name: "missing command", cfg: data.ModelConfig{ID: "p", Persistent: true, Managed: true, Port: 18080}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ensurePersistentExecutor(context.Background(), &tc.cfg, nil); err == nil {
				t.Fatal("expected invalid persistent model configuration to fail")
			}
		})
	}
}

func TestPersistentExecutorReusesReadyEndpointWithoutPool(t *testing.T) {
	port := freePersistentTestPort(t)
	stop := startPersistentHTTPServer(t, port)
	defer stop()
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "llama.cpp", Command: "unused"}
	setTestAppConfig(t, &data.AppConfig{Models: []data.ModelConfig{cfg}})
	resetExecutorPoolIncludingPending()

	original := persistentLaunchFn
	persistentLaunchFn = func(context.Context, *data.ModelConfig, chan<- any) error {
		t.Fatal("ready persistent endpoint must not be launched")
		return nil
	}
	t.Cleanup(func() { persistentLaunchFn = original })

	for _, isolated := range []bool{false, true} {
		rt := &AgentRuntime{ID: fmt.Sprintf("run-%v", isolated), ModelID: cfg.ID, Isolation: isolated}
		url, _, err := EnsureExecutorForRun(context.Background(), rt, nil)
		if err != nil {
			t.Fatal(err)
		}
		if url != persistentModelURL(&cfg) {
			t.Fatalf("unexpected URL %q", url)
		}
		if rt.ExecutorHandle != nil {
			t.Fatal("persistent endpoint must not acquire pool ownership")
		}
		ReleaseRunExecutors(rt)
	}
	if got := poolSize(); got != 0 {
		t.Fatalf("persistent endpoint created %d pool entries", got)
	}
}

func TestPersistentExecutorCoordinatesConcurrentStartup(t *testing.T) {
	port := freePersistentTestPort(t)
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "llama.cpp", Command: "unused"}
	setTestAppConfig(t, &data.AppConfig{Models: []data.ModelConfig{cfg}})
	resetExecutorPoolIncludingPending()

	original := persistentLaunchFn
	var mu sync.Mutex
	calls := 0
	persistentLaunchFn = func(ctx context.Context, _ *data.ModelConfig, _ chan<- any) error {
		mu.Lock()
		calls++
		mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		stop := startPersistentHTTPServer(t, port)
		t.Cleanup(stop)
		return nil
	}
	t.Cleanup(func() { persistentLaunchFn = original })

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rt := &AgentRuntime{ID: fmt.Sprintf("run-%d", i), ModelID: cfg.ID, Isolation: true}
			_, _, err := EnsureExecutorForRun(context.Background(), rt, nil)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("persistent launch called %d times; want 1", calls)
	}
}

func TestPersistentExecutorWaiterReceivesLaunchFailure(t *testing.T) {
	port := freePersistentTestPort(t)
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "test", Command: "unused"}
	setTestAppConfig(t, &data.AppConfig{Models: []data.ModelConfig{cfg}})
	resetExecutorPoolIncludingPending()
	original := persistentLaunchFn
	started := make(chan struct{})
	release := make(chan struct{})
	persistentLaunchFn = func(context.Context, *data.ModelConfig, chan<- any) error {
		close(started)
		<-release
		return fmt.Errorf("launch failed")
	}
	t.Cleanup(func() { persistentLaunchFn = original })

	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, _, err := ensurePersistentExecutor(context.Background(), &cfg, nil)
			errs <- err
		}()
	}
	<-started
	config.executorMu.RLock()
	pending := config.StartingExecutors[cfg.ID]
	config.executorMu.RUnlock()
	if pending == nil {
		t.Fatal("persistent launch was not registered")
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-errs; err == nil || err.Error() != "launch failed" {
			t.Fatalf("waiter error = %v; want launch failure", err)
		}
	}
}

func TestPersistentProcessSurvivesCleanupAndRelease(t *testing.T) {
	port := freePersistentTestPort(t)
	stop := startPersistentHTTPServer(t, port)
	defer stop()
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "test"}
	setTestAppConfig(t, &data.AppConfig{Models: []data.ModelConfig{cfg}})
	resetExecutorPoolIncludingPending()

	process := exec.Command("sleep", "30")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = process.Process.Kill()
		_, _ = process.Process.Wait()
	}()
	config.executorMu.Lock()
	config.ActiveExecutors["chat"] = &ActiveExecutor{ModelID: cfg.ID, Process: process.Process, Port: port}
	config.executorMu.Unlock()
	stopManagedExecutor(config.ActiveExecutors["chat"])
	Cleanup()

	if err := syscall.Kill(process.Process.Pid, 0); err != nil {
		t.Fatalf("persistent process was stopped: %v", err)
	}
}

func TestPersistentContainerRunArgsUseFixedPort(t *testing.T) {
	cfg := data.ModelConfig{
		ID: "persistent", Persistent: true, Managed: true, Port: 18080,
		Params: []string{"--model", "model.gguf"}, PortFlag: "--port",
		Container: &data.ContainerSettings{Image: "image", GPUBackend: "cuda"},
	}
	args := persistentContainerRunArgs(&cfg, "clanker-persistent")
	joined := strings.Join(args, " ")
	for _, want := range []string{"18080:8081", "nvidia.com/gpu=all", "image --model model.gguf --port 8081"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("container args %q do not contain %q", joined, want)
		}
	}
}

func freePersistentTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func startPersistentHTTPServer(t *testing.T, port int) func() {
	t.Helper()
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	return func() {
		_ = server.Close()
		_ = listener.Close()
	}
}

func TestPersistentProcessCancellationKillsOwnLaunch(t *testing.T) {
	if os.Getenv("CLANKER_PERSISTENT_HELPER") == "sleep" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	port := freePersistentTestPort(t)
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "test", Command: os.Args[0], Params: []string{"-test.run=TestPersistentProcessCancellationKillsOwnLaunch"}}
	t.Setenv("CLANKER_PERSISTENT_HELPER", "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- launchPersistentProcess(ctx, &cfg, nil) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("persistent launch did not stop after cancellation")
	}
}

func TestPersistentProcessLaunchDetachesAndSurvivesParent(t *testing.T) {
	if os.Getenv("CLANKER_PERSISTENT_HELPER") == "1" {
		listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("CLANKER_PERSISTENT_HELPER_PORT"))
		if err != nil {
			os.Exit(2)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		_ = http.Serve(listener, mux)
		os.Exit(0)
	}
	port := freePersistentTestPort(t)
	t.Setenv("CLANKER_PERSISTENT_HELPER", "1")
	t.Setenv("CLANKER_PERSISTENT_HELPER_PORT", fmt.Sprint(port))
	cfg := data.ModelConfig{ID: "persistent", Persistent: true, Managed: true, Port: port, Executor: "test", Command: os.Args[0], Params: []string{"-test.run=TestPersistentProcessLaunchDetachesAndSurvivesParent"}}
	cfg.Executor = "llama.cpp"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := launchPersistentProcess(ctx, &cfg, nil); err != nil {
		t.Fatal(err)
	}
	if !portListening(port) {
		t.Fatal("persistent helper did not listen")
	}
	pid := persistentHelperPID(t, port)
	if pid == 0 {
		t.Fatal("could not identify persistent helper process")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
}

func persistentHelperPID(t *testing.T, port int) int {
	t.Helper()
	out, err := exec.Command("sh", "-c", "for p in /proc/[0-9]*; do if tr '\\0' ' ' < $p/cmdline 2>/dev/null | grep -q 'TestPersistentProcessLaunchDetachesAndSurvivesParent'; then echo ${p##*/}; fi; done").Output()
	if err != nil {
		return 0
	}
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err == nil && pid != os.Getpid() {
			return pid
		}
	}
	return 0
}
