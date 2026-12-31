package planner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func tierMixedFixture(t *testing.T) (*ledger.DB, TierFile) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	db, op := tierFixture(t)
	op.Targets = op.Targets[:1]
	op.Roots = op.Roots[:1]
	if err := ApplyTierFile(t.Context(), db, op, true); err != nil {
		t.Fatal(err)
	}
	op.Action = "release"
	return db, op
}

func TestTierCloudConsentAndUndo(t *testing.T) {
	db, op := tierMixedFixture(t)
	if err := CheckTierTargets(op); !errors.Is(err, errTierPeers) {
		t.Fatal("one local peer must not suffice", err)
	}
	if err := ApplyTierFile(t.Context(), db, op, true); !errors.Is(err, errTierPeers) {
		t.Fatal("one local peer must not suffice", err)
	}
	calls := 0
	op.CloudCheck = func(context.Context) error { calls++; return nil }
	raw, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	var decoded TierFile
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded.CloudCheck != nil {
		t.Fatal("serialized cloud capability", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = CheckTierTargetsContext(ctx, op); !errors.Is(err, context.Canceled) {
		t.Fatal("preview ignored cancellation", err)
	}
	if err = CheckTierTargets(op); err != nil {
		t.Fatal(err)
	}
	if err = ApplyTierFile(t.Context(), db, op, false); err == nil {
		t.Fatal("missing consent")
	}
	if calls != 0 {
		t.Fatal("unexpected cloud request")
	}
	tierExpect(t, op.Source, tierData)
	if err = ApplyTierFile(t.Context(), db, op, true); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("expected exactly one cloud verification", calls)
	}
	if _, err = os.Lstat(op.Source); !os.IsNotExist(err) {
		t.Fatal("source was not moved")
	}
	logs, err := db.ListCleanupLogs(10)
	if err != nil || len(logs) != 1 || logs[0].ReplicaID != op.ReplicaID {
		t.Fatal("missing undo record", err)
	}
	tierExpect(t, logs[0].TrashedURI, tierData)
	if _, err = RestoreTrashedItem(db, logs[0].ID); err != nil {
		t.Fatal(err)
	}
	tierExpect(t, op.Source, tierData)
	tierExpect(t, op.Targets[0], tierData)
}

func TestTierCloudFailClosed(t *testing.T) {
	for _, name := range []string{"no-local", "corrupt-local", "hard-link", "denied", "expired", "cancelled", "peer-changed", "source-changed", "peer-replaced", "protected"} {
		t.Run(name, func(t *testing.T) {
			db, op := tierMixedFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			target := op.Targets[0]
			wantCalls := 1
			wantSource := tierData
			corrupt := func(path string) {
				t.Helper()
				before, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, []byte("different data"), 0600); err != nil {
					t.Fatal(err)
				}
				if err = os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "no-local":
				op.Roots = nil
				op.Targets = nil
				wantCalls = 0
			case "corrupt-local":
				corrupt(target)
				wantCalls = 0
			case "hard-link":
				if err := os.Rename(target, target+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(op.Source, target); err != nil {
					t.Skip(err)
				}
				wantCalls = 0
			}
			calls := 0
			op.CloudCheck = func(context.Context) error {
				calls++
				switch name {
				case "denied":
					return errors.New("permission denied")
				case "expired":
					return context.DeadlineExceeded
				case "cancelled":
					cancel()
				case "peer-changed":
					corrupt(target)
				case "source-changed":
					corrupt(op.Source)
					wantSource = "different data"
				case "peer-replaced":
					if err := os.Rename(target, target+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(target, []byte(tierData), 0600); err != nil {
						t.Fatal(err)
					}
				case "protected":
					if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: op.SourceRoot}); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			if err := ApplyTierFile(ctx, db, op, true); err == nil {
				t.Fatal("unsafe release accepted")
			}
			if calls != wantCalls {
				t.Fatalf("cloud calls = %d; want %d", calls, wantCalls)
			}
			tierExpect(t, op.Source, wantSource)
			logs, err := db.ListCleanupLogs(10)
			if err != nil || len(logs) > 0 {
				t.Fatal("unexpected trash record", err)
			}
			rep, err := db.GetReplicaByID(op.ReplicaID)
			if err != nil || rep.Status != "active" {
				t.Fatal("source no longer active", err)
			}
		})
	}
}
