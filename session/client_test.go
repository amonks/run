package session

import (
	"testing"

	"monks.co/run/task"
)

func TestClientStatus(t *testing.T) {
	_, client := newTestSession(t, "test", nil,
		task.FuncTask(nil, task.TaskMetadata{ID: "a", Type: "short"}),
		task.FuncTask(nil, task.TaskMetadata{ID: "root", Type: "long", Dependencies: []string{"a"}}),
	)

	status, err := client.Status()
	if err != nil {
		t.Fatal(err)
	}

	if status.Session != "test" {
		t.Errorf("session = %q, want %q", status.Session, "test")
	}
	if len(status.Tasks) != 2 {
		t.Fatalf("got %d tasks, want 2", len(status.Tasks))
	}
}

func TestClientRestart(t *testing.T) {
	_, client := newTestSession(t, "test", nil,
		task.FuncTask(nil, task.TaskMetadata{ID: "root", Type: "long"}),
	)

	// Should not error (task exists, invalidate is fire-and-forget).
	if err := client.Restart("root"); err != nil {
		t.Fatal(err)
	}
}

func TestClientEnableDisableLog(t *testing.T) {
	_, client := newTestSession(t, "test", nil,
		task.FuncTask(nil, task.TaskMetadata{ID: "root", Type: "long"}),
	)

	path, err := client.EnableLog("root")
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		t.Error("expected non-empty log path")
	}

	if err := client.DisableLog("root"); err != nil {
		t.Fatal(err)
	}
}

func TestClientConnectNonexistent(t *testing.T) {
	_, err := connectTo("/tmp/nonexistent-run-test.sock")
	if err == nil {
		t.Fatal("expected error connecting to nonexistent socket")
	}
}
