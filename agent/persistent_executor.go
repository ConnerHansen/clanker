package agent

import (
	"clankerv2/data"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var persistentLaunchFn = launchPersistentExecutor

func ensurePersistentExecutor(ctx context.Context, modelCfg *data.ModelConfig, respChan chan<- any) (string, map[string]string, error) {
	if !modelCfg.Managed {
		return "", nil, fmt.Errorf("persistent model %q must also be managed", modelCfg.ID)
	}
	if modelCfg.Port < 1 || modelCfg.Port > 65535 {
		return "", nil, fmt.Errorf("persistent model %q requires a valid fixed port", modelCfg.ID)
	}
	if modelCfg.URL != "" {
		return "", nil, fmt.Errorf("persistent model %q must use port instead of url", modelCfg.ID)
	}
	if modelCfg.Container == nil && modelCfg.Command == "" {
		return "", nil, fmt.Errorf("persistent model %q has no command", modelCfg.ID)
	}

	url := persistentModelURL(modelCfg)
	if ready, detail := probePersistentEndpoint(modelCfg); ready {
		return url, substituteHeaders(modelCfg.Headers), nil
	} else if strings.HasPrefix(detail, "HTTP 503") {
		// llama.cpp returns 503 while an existing model is still loading.
		if err := waitPersistentEndpoint(ctx, modelCfg, respChan); err != nil {
			return "", nil, err
		}
		return url, substituteHeaders(modelCfg.Headers), nil
	}

	for {
		config.executorMu.Lock()
		if pending, ok := config.StartingExecutors[modelCfg.ID]; ok {
			config.executorMu.Unlock()
			select {
			case <-pending.done:
				if pending.err != nil {
					return "", nil, pending.err
				}
				if ready, _ := probePersistentEndpoint(modelCfg); ready {
					return url, substituteHeaders(modelCfg.Headers), nil
				}
				continue
			case <-ctx.Done():
				return "", nil, ctx.Err()
			}
		}
		if modelCfg.Container == nil && portListening(modelCfg.Port) {
			config.executorMu.Unlock()
			return "", nil, fmt.Errorf("persistent model %q port %d is occupied but not ready", modelCfg.ID, modelCfg.Port)
		}
		pending := &pendingLaunch{modelID: modelCfg.ID, done: make(chan struct{})}
		config.StartingExecutors[modelCfg.ID] = pending
		config.executorMu.Unlock()

		msg := fmt.Sprintf("Starting persistent managed service for %s on port %d", modelCfg.ID, modelCfg.Port)
		log.Println(msg)
		sendConsole(respChan, msg)
		err := persistentLaunchFn(ctx, modelCfg, respChan)
		pending.err = err
		settlePending(modelCfg.ID, pending)
		if err != nil {
			return "", nil, err
		}
		return url, substituteHeaders(modelCfg.Headers), nil
	}
}

func isPersistentModel(modelID string) bool {
	cfg := GetAppConfig()
	if cfg == nil {
		return false
	}
	modelCfg := cfg.GetModelByID(modelID)
	return modelCfg != nil && modelCfg.Persistent
}

func persistentModelURL(modelCfg *data.ModelConfig) string {
	return fmt.Sprintf("http://localhost:%d", modelCfg.Port)
}

func probePersistentEndpoint(modelCfg *data.ModelConfig) (bool, string) {
	probeURL := persistentModelURL(modelCfg)
	if modelCfg.Executor == "llama.cpp" {
		probeURL += "/health"
	}
	return probeServer(probeURL)
}

func launchPersistentExecutor(ctx context.Context, modelCfg *data.ModelConfig, respChan chan<- any) error {
	if modelCfg.Container != nil {
		return launchPersistentContainer(ctx, modelCfg, respChan)
	}
	return launchPersistentProcess(ctx, modelCfg, respChan)
}

func persistentParams(modelCfg *data.ModelConfig) []string {
	params := append([]string(nil), modelCfg.Params...)
	if modelCfg.PortFlag == "" {
		return params
	}
	actualPort := strconv.Itoa(modelCfg.Port)
	if modelCfg.Container != nil {
		actualPort = "8081"
	}
	if strings.Contains(modelCfg.PortFlag, "${PORT}") {
		return append(params, strings.ReplaceAll(modelCfg.PortFlag, "${PORT}", actualPort))
	}
	return append(params, modelCfg.PortFlag, actualPort)
}

func launchPersistentProcess(ctx context.Context, modelCfg *data.ModelConfig, respChan chan<- any) error {
	params := persistentParams(modelCfg)
	cmd := exec.Command(modelCfg.Command, params...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := os.MkdirAll(sessionLogDir, 0o755); err != nil {
		return fmt.Errorf("create persistent executor log directory: %w", err)
	}
	logPath := filepath.Join(sessionLogDir, "persistent-"+strings.NewReplacer("/", "-", "\\", "-").Replace(modelCfg.ID)+".log")
	output, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open persistent executor log: %w", err)
	}
	cmd.Stdout = output
	cmd.Stderr = output
	if err := cmd.Start(); err != nil {
		output.Close()
		return fmt.Errorf("failed to start persistent executor: %w", err)
	}
	output.Close()

	msg := fmt.Sprintf("Waiting for persistent server %q to become ready (timeout 10m)...", modelCfg.ID)
	sendConsole(respChan, msg)
	err = waitPersistentReady(ctx, modelCfg, cmd, "", false, respChan)
	if err != nil {
		return err
	}
	msg = "Persistent server is ready!"
	sendConsole(respChan, msg)
	return nil
}

func launchPersistentContainer(ctx context.Context, modelCfg *data.ModelConfig, respChan chan<- any) error {
	name := fmt.Sprintf("clanker-%s", modelCfg.ID)
	status, _, exists := containerState(name)
	created := false
	cleanupOnFailure := false
	var cmd *exec.Cmd

	if exists {
		if status == "running" {
			return waitPersistentContainer(ctx, modelCfg, name, respChan, false)
		}
		cleanupOnFailure = true
		cmd = exec.Command("podman", "start", name)
	} else {
		args := persistentContainerRunArgs(modelCfg, name)
		cmd = exec.Command("podman", args...)
		created = true
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		// Another Clanker instance may have won the fixed-name/port race.
		if ready, _ := probePersistentEndpoint(modelCfg); ready {
			return nil
		}
		if _, _, exists := containerState(name); exists || portListening(modelCfg.Port) {
			return waitPersistentContainer(ctx, modelCfg, name, respChan, false)
		}
		return fmt.Errorf("failed to start persistent container %q: %v: %s", name, err, strings.TrimSpace(string(output)))
	}

	err := waitPersistentContainer(ctx, modelCfg, name, respChan, cleanupOnFailure || created)
	if err != nil && created {
		_ = exec.Command("podman", "rm", "-f", name).Run()
	}
	return err
}

func persistentContainerRunArgs(modelCfg *data.ModelConfig, name string) []string {
	args := []string{"run", "-d", "--name", name, "-p", fmt.Sprintf("%d:8081", modelCfg.Port)}
	switch strings.ToLower(modelCfg.Container.GPUBackend) {
	case "cuda":
		args = append(args, "--device", "nvidia.com/gpu=all")
	case "vulkan":
		args = append(args, "--device", "/dev/dri")
	}
	args = append(args, modelCfg.Container.Args...)
	for hostPath, containerPath := range modelCfg.Container.VolumeMappings {
		args = append(args, "-v", fmt.Sprintf("%s:%s:Z", hostPath, containerPath))
	}
	args = append(args, modelCfg.Container.Image)
	return append(args, persistentParams(modelCfg)...)
}

func waitPersistentContainer(ctx context.Context, modelCfg *data.ModelConfig, name string, respChan chan<- any, cleanupOnFailure bool) error {
	msg := fmt.Sprintf("Waiting for persistent container %q to become ready (timeout 10m)...", name)
	sendConsole(respChan, msg)
	return waitPersistentReady(ctx, modelCfg, nil, name, cleanupOnFailure, respChan)
}

// waitPersistentReady monitors a launch only until its endpoint is ready. A
// persistent process is then released rather than retained as an executor.
func waitPersistentReady(ctx context.Context, modelCfg *data.ModelConfig, proc *exec.Cmd, containerName string, cleanupContainer bool, respChan chan<- any) error {
	deadline := time.NewTimer(10 * time.Minute)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	for {
		ready, detail := probePersistentEndpoint(modelCfg)
		if ready {
			if proc != nil {
				if err := proc.Process.Release(); err != nil {
					log.Printf("Could not release persistent process for %s: %v", modelCfg.ID, err)
				}
			}
			return nil
		}

		if proc != nil {
			exited, code, err := pollPersistentProcess(proc.Process.Pid)
			if err != nil {
				stopPersistentProcess(proc)
				return fmt.Errorf("monitor persistent executor process: %w", err)
			}
			if exited {
				if portListening(modelCfg.Port) {
					// Another launcher won the fixed-port race. Keep probing its endpoint.
					proc = nil
				} else {
					stopPersistentProcess(proc)
					return fmt.Errorf("persistent executor process died during startup (exit code %d); last probe: %s", code, detail)
				}
			}
		}

		if containerName != "" {
			status, stateDetail, ok := containerState(containerName)
			if !ok {
				return fmt.Errorf("persistent container %q disappeared during startup", containerName)
			}
			if status == "exited" || status == "dead" {
				return fmt.Errorf("persistent container %q failed to launch (state %s %s)", containerName, status, stateDetail)
			}
		}

		select {
		case <-ctx.Done():
			cleanupPersistentLaunch(proc, containerName, cleanupContainer)
			return ctx.Err()
		case <-deadline.C:
			cleanupPersistentLaunch(proc, containerName, cleanupContainer)
			return fmt.Errorf("timed out waiting for persistent server to become ready after 10 minutes")
		case <-tick.C:
		}
	}
}

func waitPersistentEndpoint(ctx context.Context, modelCfg *data.ModelConfig, respChan chan<- any) error {
	return waitPersistentReady(ctx, modelCfg, nil, "", false, respChan)
}

// pollPersistentProcess reaps an exited child without leaving a zombie. A zero
// pid means the process is still running.
func pollPersistentProcess(pid int) (bool, int, error) {
	var status syscall.WaitStatus
	done, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
	if err != nil {
		if errors.Is(err, syscall.ECHILD) {
			return true, -1, nil
		}
		return false, -1, err
	}
	if done == 0 {
		return false, -1, nil
	}
	if status.Exited() {
		return true, status.ExitStatus(), nil
	}
	if status.Signaled() {
		return true, 128 + int(status.Signal()), nil
	}
	return true, -1, nil
}

func stopPersistentProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	var status syscall.WaitStatus
	for {
		done, err := syscall.Wait4(cmd.Process.Pid, &status, 0, nil)
		if err != nil {
			if errors.Is(err, syscall.ECHILD) {
				return
			}
			return
		}
		if done == cmd.Process.Pid {
			return
		}
	}
}

func cleanupPersistentLaunch(proc *exec.Cmd, containerName string, cleanupContainer bool) {
	if proc != nil {
		stopPersistentProcess(proc)
	}
	if cleanupContainer && containerName != "" {
		_ = exec.Command("podman", "stop", containerName).Run()
	}
}

func portListening(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
