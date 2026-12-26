package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/orivstelq/workflow-failure-lab/internal/lab"
	"github.com/orivstelq/workflow-failure-lab/internal/web"
)

const version = "1.0.0"

var commit = "development"

const usage = `Workflow Failure Lab

  wflab serve [--workspace DIR] [--port 8765]
  wflab validate SCENARIO.json
  wflab run [--workspace DIR] SCENARIO.json
  wflab run [--workspace DIR] --saved SCENARIO_ID
  wflab list [--workspace DIR] [--scenarios]
  wflab inspect [--workspace DIR] [--recording] RUN_ID
  wflab compare [--workspace DIR] LEFT_ID RIGHT_ID
  wflab check [--policy POLICY.json] [--recording] INPUT.json
  wflab campaign [--policy POLICY.json] [--seed N] [--trials N] [--shrink N] [--output NEW_DIR] SCENARIO.json
  wflab compare --recordings LEFT.json RIGHT.json
  wflab import [--workspace DIR] RECORDING.json
  wflab qualify [--text] SUITE.json
  wflab replay RECORDING.json
  wflab version
  wflab example [--suite]

Use - to read JSON from standard input. WFLAB_WORKSPACE sets the default directory.
`

type commandError struct {
	code    int
	message string
}

func (e commandError) Error() string { return e.message }

func usageError(message string) error { return commandError{2, message} }

func output(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func main() {
	if err := execute(os.Args[1:]); err != nil {
		code := 1
		payload := struct {
			Error  string              `json:"error"`
			Fields lab.ValidationError `json:"fields,omitempty"`
		}{Error: err.Error()}
		var command commandError
		if errors.As(err, &command) {
			code = command.code
		}
		if errors.As(err, &payload.Fields) {
			code = 2
		}
		_ = json.NewEncoder(os.Stderr).Encode(payload)
		os.Exit(code)
	}
}

func execute(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	command, rest := args[0], args[1:]
	if command == "check" || command == "campaign" {
		return checkCommand(command, rest)
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var path, saved string
	var port int
	var scenarios, recording, recordings, suite, human bool
	switch command {
	case "serve", "run", "list", "inspect", "compare", "import":
		f.StringVar(&path, "workspace", os.Getenv("WFLAB_WORKSPACE"), "workspace directory")
	}
	switch command {
	case "serve":
		f.IntVar(&port, "port", 8765, "loopback port (0 selects an available port)")
	case "run":
		f.StringVar(&saved, "saved", "", "run a saved scenario ID")
	case "list":
		f.BoolVar(&scenarios, "scenarios", false, "list saved scenarios")
	case "inspect":
		f.BoolVar(&recording, "recording", false, "export a completed run recording")
	case "compare":
		f.BoolVar(&recordings, "recordings", false, "compare two exported recordings")
	case "example":
		f.BoolVar(&suite, "suite", false, "generate a qualification definition")
	case "qualify":
		f.BoolVar(&human, "text", false, "print a human-readable report")
	case "validate", "replay", "version", "import":
	default:
		return usageError("unknown command " + command)
	}
	if err := f.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return nil
		}
		return usageError(err.Error())
	}
	expected := 0
	switch command {
	case "run":
		if saved == "" {
			expected = 1
		}
	case "validate", "inspect", "replay", "import", "qualify":
		expected = 1
	case "compare":
		expected = 2
	}
	if f.NArg() != expected {
		return usageError(fmt.Sprintf("%s requires %d positional arguments", command, expected))
	}

	switch command {
	case "version":
		sqlite, source, err := lab.SQLiteVersion()
		if err != nil {
			return err
		}
		return output(map[string]string{"version": version, "commit": commit, "go": runtime.Version(), "sqlite": sqlite, "sqliteSourceId": source, "os": runtime.GOOS, "arch": runtime.GOARCH})
	case "qualify":
		raw, err := load(f.Arg(0), lab.MaxSuite)
		if err != nil {
			return err
		}
		d, err := lab.ParseSuite(raw)
		if err != nil {
			return usageError(err.Error())
		}
		return qualify(d, human)
	case "example":
		if suite {
			d, err := lab.ExampleSuite()
			if err != nil {
				return err
			}
			return output(d)
		}
		s, err := lab.Example()
		if err != nil {
			return err
		}
		return output(s)
	case "validate":
		s, err := loadScenario(f.Arg(0))
		if err != nil {
			return err
		}
		return output(map[string]any{"valid": true, "name": s.Name, "steps": len(s.Steps)})
	case "compare":
		if recordings {
			if f.Arg(0) == "-" && f.Arg(1) == "-" {
				return usageError("only one recording can be read from standard input")
			}
			left, err := loadRecording(f.Arg(0))
			if err != nil {
				return fmt.Errorf("left recording: %w", err)
			}
			right, err := loadRecording(f.Arg(1))
			if err != nil {
				return fmt.Errorf("right recording: %w", err)
			}
			return output(lab.CompareRecordings(left, right))
		}
	case "replay":
		raw, err := load(f.Arg(0), lab.MaxRecording)
		if err != nil {
			return err
		}
		result, err := lab.Replay(raw)
		if err != nil {
			return recordingError(err)
		}
		if err := output(result); err != nil {
			return err
		}
		if !result.Verified {
			return commandError{4, "replay diverged"}
		}
		return nil
	}

	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		path = filepath.Join(dir, "wflab")
	}
	var s lab.Scenario
	if command == "run" && saved == "" {
		var err error
		s, err = loadScenario(f.Arg(0))
		if err != nil {
			return err
		}
	}
	var portable []byte
	if command == "import" {
		raw, err := load(f.Arg(0), lab.MaxRecording)
		if err != nil {
			return err
		}
		if _, err = lab.ParseRecording(raw); err != nil {
			return recordingError(err)
		}
		portable = raw
	}
	open := lab.Open
	if command == "list" || command == "inspect" || command == "compare" {
		open = lab.OpenReadOnly
	}
	store, err := open(path)
	if err != nil {
		return err
	}
	defer store.Close()

	switch command {
	case "serve":
		return serve(store, port)
	case "import":
		run, result, err := store.Import(portable)
		if err != nil {
			return recordingError(err)
		}
		if !result.Verified {
			if err := output(result); err != nil {
				return err
			}
			return commandError{4, "recording diverged and was not imported"}
		}
		return output(run.RunSummary)
	case "run":
		if saved != "" {
			sc, err := store.Scenario(saved)
			if err != nil {
				return err
			}
			s = sc.Scenario
		}
		result, err := store.Run(s, saved)
		if err != nil {
			return err
		}
		if err := output(result.RunSummary); err != nil {
			return err
		}
		if result.Outcome.Status == lab.Failed {
			return commandError{3, "workflow reached terminal failure"}
		}
	case "list":
		if scenarios {
			items, err := store.Scenarios()
			if err != nil {
				return err
			}
			return output(items)
		}
		runs, err := store.Runs()
		if err != nil {
			return err
		}
		return output(runs)
	case "inspect":
		if recording {
			data, err := store.Export(f.Arg(0))
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(os.Stdout, string(data))
			return err
		}
		run, err := store.Inspect(f.Arg(0))
		if err != nil {
			return err
		}
		return output(run)
	case "compare":
		left, err := store.Inspect(f.Arg(0))
		if err != nil {
			return err
		}
		right, err := store.Inspect(f.Arg(1))
		if err != nil {
			return err
		}
		return output(lab.Compare(left, right))
	}
	return nil
}

func recordingError(err error) error {
	if errors.Is(err, lab.ErrInvalidRecording) || errors.Is(err, lab.ErrIncomplete) {
		return usageError(err.Error())
	}
	return err
}

func loadRecording(path string) (lab.Recording, error) {
	raw, err := load(path, lab.MaxRecording)
	if err != nil {
		return lab.Recording{}, err
	}
	recorded, err := lab.ParseRecording(raw)
	return recorded, recordingError(err)
}

func loadScenario(path string) (lab.Scenario, error) {
	raw, err := load(path, lab.MaxScenario)
	if err != nil {
		return lab.Scenario{}, err
	}
	return lab.ParseScenario(raw)
}

func load(path string, limit int) ([]byte, error) {
	in := os.Stdin
	if path != "-" {
		var err error
		in, err = os.Open(path)
		if err != nil {
			return nil, err
		}
		defer in.Close()
	}
	data, err := io.ReadAll(io.LimitReader(in, int64(limit)+1))
	if err == nil && len(data) > limit {
		return nil, usageError(fmt.Sprintf("JSON exceeds %d bytes", limit))
	}
	return data, err
}

func serve(store *lab.Workspace, port int) error {
	if port < 0 || port > 65535 {
		return usageError("port must be between 0 and 65535")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	server := &http.Server{
		Handler: web.New(store, host), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		stopped <- server.Shutdown(shutdown)
	}()
	fmt.Printf("http://%s\n", host)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}
