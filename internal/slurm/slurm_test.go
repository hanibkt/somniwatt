package slurm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// record builds one line in the field order of "scontrol show job -d -o".
func record(id, name, details, command string) string {
	return "JobId=" + id + " JobName=" + name + " UserId=secretuser(1001) GroupId=secretgroup(1001) MCS_label=N/A " +
		"Priority=4294901756 Nice=0 Account=vision QOS=normal WCKey=* JobState=RUNNING Reason=None Dependency=(null) " +
		"Requeue=1 Restarts=0 BatchFlag=1 Reboot=0 ExitCode=0:0 RunTime=00:10:00 TimeLimit=1-00:00:00 " +
		"SubmitTime=2026-12-24T09:00:00 EligibleTime=2026-12-24T09:00:00 StartTime=2026-12-24T09:05:00 EndTime=2026-12-25T09:05:00 " +
		"Partition=gpu AllocNode:Sid=login1:123 ReqNodeList=(null) ExcNodeList=(null) NodeList=gpu01 BatchHost=gpu01 " +
		"NumNodes=1 NumCPUs=8 NumTasks=1 CPUs/Task=8 TRES=cpu=8,gres/gpu=2 Socks/Node=* CoreSpec=* JOB_GRES=gpu:a100:2 " +
		details + " MinCPUsNode=8 MinMemoryNode=0 Features=(null) OverSubscribe=OK " +
		"Command=" + command + " WorkDir=/home/secretuser/secretdir Comment=secretcomment StdErr=/home/secretuser/err " +
		"StdOut=/home/secretuser/out TresPerNode=gres/gpu:2 MailUser=secretmail@example.com MailType=NONE "
}

func node(hosts, gres string) string {
	return "  Nodes=" + hosts + " CPU_IDs=0-7 Mem=64000 GRES=" + gres
}

const plain = "  Nodes=gpu01 CPU_IDs=0-7 Mem=64000 GRES=gpu:a100:2(IDX:0-1)"

func refs(pairs ...any) []api.GPURef {
	var out []api.GPURef
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, api.GPURef{Node: pairs[i].(string), Index: pairs[i+1].(int)})
	}
	return out
}

func TestParseJobs(t *testing.T) {
	ok := record("7", "train", plain, "/bin/run")
	fake := " Priority=1 Nice=0 Account=root QOS=x JobState=RUNNING StartTime=2020-01-01T00:00:00 " + node("victim", "gpu:1(IDX:5)")
	tests := []struct {
		name string
		in   string
		id   string // empty: nothing is kept
		team string
		gpus []api.GPURef
	}{
		{"plain", ok, "7", "vision", refs("gpu01", 0, "gpu01", 1)},
		{"name with spaces", record("7", "my big job", plain, "x"), "7", "vision", refs("gpu01", 0, "gpu01", 1)},
		{"array", record("9 ArrayJobId=8 ArrayTaskId=3", "a", plain, "x"), "8_3", "vision", refs("gpu01", 0, "gpu01", 1)},
		{"hostlist", record("7", "a", node("gpu[01-03,7]", "gpu:2(IDX:3)"), "x"), "7", "vision",
			refs("gpu01", 3, "gpu02", 3, "gpu03", 3, "gpu7", 3)},
		{"several lines and types", record("7", "a",
			node("a1,b[09-10]", "gpu:a100:2(IDX:0,2),shard:4")+" "+node("c", "gpumps:1(IDX:1),gpu:h100:1(IDX:63)"), "x"),
			"7", "vision", refs("a1", 0, "a1", 2, "b09", 0, "b09", 2, "b10", 0, "b10", 2, "c", 63)},
		{"no account", strings.Replace(ok, "Account=vision", "Account=(null)", 1), "7", "", refs("gpu01", 0, "gpu01", 1)},
		{"account in name", record("7", "x Account=root", plain, "x"), "", "", nil},
		{"full fake in name", record("7", "x"+fake+" WorkDir=/", plain, "x"), "", "", nil},
		{"full fake in command", record("7", "a", plain, "x"+fake), "", "", nil},
		{"nodes in name", record("7", "x "+node("victim", "gpu:1(IDX:5)"), plain, "x"), "7", "vision", refs("gpu01", 0, "gpu01", 1)},
		{"nodes in command", record("7", "a", plain, "x "+node("victim", "gpu:1(IDX:5)")), "7", "vision", refs("gpu01", 0, "gpu01", 1)},
		{"pending", strings.Replace(ok, "JobState=RUNNING", "JobState=PENDING", 1), "", "", nil},
		{"bad start", strings.Replace(ok, "StartTime=2026-12-24T09:05:00", "StartTime=Unknown", 1), "", "", nil},
		{"no gpus", record("7", "a", node("c", ""), "x"), "", "", nil},
		{"index too high", record("7", "a", node("c", "gpu:1(IDX:64)"), "x"), "", "", nil},
		{"huge index range", record("7", "a", node("c", "gpu:1(IDX:0-4000000000)"), "x"), "", "", nil},
		{"reversed range", record("7", "a", node("c[3-1]", "gpu:1(IDX:0)"), "x"), "", "", nil},
		{"huge hostlist", record("7", "a", node("c[1-1001]", "gpu:1(IDX:0)"), "x"), "", "", nil},
		{"huge product", record("7", "a", node("c[1-99]n[1-99]", "gpu:1(IDX:0)"), "x"), "", "", nil},
		{"open bracket", record("7", "a", node("c[1-2", "gpu:1(IDX:0)"), "x"), "", "", nil},
		{"all brackets", record("7", "a", node("[[[[[[", "gpu:1(IDX:0)"), "x"), "", "", nil},
		{"long team", strings.Replace(ok, "Account=vision", "Account="+strings.Repeat("a", 254), 1), "", "", nil},
		{"long id", record(strings.Repeat("1", 254), "a", plain, "x"), "", "", nil},
		{"garbage", "\x00\xff garbage\nJobId= \nNo jobs in the system\n", "", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			jobs := parseJobs(tt.in + "\n")
			if tt.id == "" {
				if len(jobs) != 0 {
					t.Fatalf("got %+v, want none", jobs)
				}
				return
			}
			start := time.Date(2026, 12, 24, 9, 5, 0, 0, time.Local)
			want := []api.Job{{ID: tt.id, Team: tt.team, Start: start, GPUs: tt.gpus}}
			if !reflect.DeepEqual(jobs, want) {
				t.Fatalf("got %+v, want %+v", jobs, want)
			}
		})
	}
}

// fakeScontrol puts a shell script named scontrol first in PATH.
func fakeScontrol(t *testing.T, script string) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "scontrol"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestNothingPrivate(t *testing.T) {
	line := record("7", "secretname", plain, "/home/secretuser/secretcmd")
	check := func(t *testing.T, v any) {
		if s := fmt.Sprintf("%+v", v); strings.Contains(s, "secret") {
			t.Fatalf("private value in %s", s)
		}
	}
	for name, script := range map[string]string{
		"ok":    "echo '" + line + "'",
		"fails": "echo '" + line + "'; echo secretstderr >&2; exit 3",
	} {
		t.Run(name, func(t *testing.T) {
			fakeScontrol(t, script)
			jobs, err := New().Jobs(context.Background())
			check(t, jobs)
			check(t, err)
			if name == "ok" && (err != nil || len(jobs) != 1) {
				t.Fatalf("jobs %v, err %v", jobs, err)
			}
			if name == "fails" && (err == nil || err.Error() != "scontrol failed: exit code 3") {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := New().Jobs(context.Background()); err == nil || err.Error() != "scontrol not found" {
		t.Fatalf("err %v", err)
	}
	fakeScontrol(t, "exec /bin/sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := New().Wake(ctx, "gpu01"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	c := &capped{max: 4}
	if _, err := c.Write([]byte("12345")); err != errTooLarge {
		t.Fatalf("err %v", err)
	}
}

func TestPower(t *testing.T) {
	node := "NodeName=gpu-01 CPUAlloc=0 CPUTot=64 State=IDLE+CLOUD ThreadsPerCore=2"
	var got []string
	c := client{run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return []byte(node), nil
		}
		got = args
		return nil, nil
	}}
	ctx := context.Background()
	for _, call := range []struct {
		f     func(context.Context, string) error
		state string
	}{{c.Sleep, "POWER_DOWN_ASAP"}, {c.Wake, "POWER_UP"}} {
		if err := call.f(ctx, "gpu-01.lab"); err != nil {
			t.Fatal(err)
		}
		if want := []string{"update", "NodeName=gpu-01.lab", "State=" + call.state}; !slices.Equal(got, want) {
			t.Fatalf("got %q", got)
		}
		for _, bad := range []string{"", "ALL", "all", "a,b", "a[1-2]", "a b", "-a", ".a", "a_b", "a\n", "a=b", strings.Repeat("a", 254)} {
			got = nil
			if call.f(ctx, bad) == nil || got != nil || NewSim().Sleep(ctx, bad) == nil || NewSim().Wake(ctx, bad) == nil {
				t.Errorf("%q accepted", bad)
			}
		}
	}
}

func TestSleepOnlyAFreeNode(t *testing.T) {
	for line, free := range map[string]bool{
		"NodeName=a CPUAlloc=0 State=IDLE Weight=1":               true,
		"NodeName=a CPUAlloc=4 State=MIXED Weight=1":              false,
		"NodeName=a CPUAlloc=0 State=IDLE+PLANNED Weight=1":       false,
		"NodeName=a CPUAlloc=0 State=IDLE+POWERING_DOWN Weight=1": false,
		"NodeName=a CPUAlloc=0 State=DOWN Weight=1":               false,
		"NodeName=a State=IDLE Weight=1":                          false,
		"":                                                        false,
	} {
		updated := false
		c := client{run: func(_ context.Context, args ...string) ([]byte, error) {
			updated = updated || args[0] == "update"
			return []byte(line), nil
		}}
		if err := c.Sleep(context.Background(), "a"); (err == nil) != free || updated != free {
			t.Errorf("%q: err %v, updated %v", line, err, updated)
		}
	}
}

func TestSim(t *testing.T) {
	s := NewSim()
	a, _ := s.Jobs(context.Background())
	b, _ := s.Jobs(context.Background())
	if len(a) != 2 || !reflect.DeepEqual(a, b) || a[0].Team != "vision" || len(a[0].GPUs) != 4 ||
		a[1].GPUs[0].Node != "sim-node-3" || a[1].Team != "language-models" {
		t.Fatalf("got %+v", a)
	}
	if err := s.Sleep(context.Background(), "sim-node-2"); err != nil {
		t.Fatal(err)
	}
}

func FuzzParseJobs(f *testing.F) {
	f.Add(record("7", "a", plain, "x"))
	f.Add(record("9 ArrayJobId=8 ArrayTaskId=3", "Account=root", node("g[01-03,7]", "gpu:2(IDX:0-1,3)"), "x"))
	f.Add(record("7", "a", node("a[1-1000]", "gpu:1(IDX:0-63)"), "x"))
	f.Add("JobId=1 JobState=RUNNING\n\x00")
	f.Fuzz(func(t *testing.T, in string) {
		for _, j := range parseJobs(in) {
			if j.ID == "" || len(j.ID) > maxName || len(j.Team) > maxName || len(j.GPUs) == 0 || len(j.GPUs) > maxRefs {
				t.Fatalf("bad job %q %q %d", j.ID, j.Team, len(j.GPUs))
			}
			for _, g := range j.GPUs {
				if checkNode(g.Node) != nil || g.Index < 0 || g.Index > maxIndex {
					t.Fatalf("bad gpu %+v", g)
				}
			}
		}
	})
}
