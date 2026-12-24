package slurm

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	maxNodes = 1000 // nodes in one hostlist
	maxIndex = 63   // highest GPU index
	maxName  = 253  // team and job id length
	maxRefs  = 1 << 18
)

var (
	// Both come before the job name, so the user cannot fake them.
	jobStart = regexp.MustCompile(`^JobId=(\d+) (?:ArrayJobId=(\d+) ArrayTaskId=(\d+) )?`)
	// One per-node line of "scontrol show job -d".
	detail  = regexp.MustCompile(` Nodes=(\S+) CPU_IDs=\S* Mem=\d+ GRES=(\S*)`)
	gpuGRES = regexp.MustCompile(`(?:^|,)gpu(?::[^:,()]+)*\(IDX:([0-9,-]+)\)`)
)

// parseJobs reads "scontrol show job -d -o": one job per line. Only the job id,
// account, start time and GPUs are taken from it.
//
// The job name, command, comment and paths are free text that can look like
// fields. A line with any key we read twice is skipped, so such text cannot
// change a job's team or GPUs; its owner can only hide the job. A line break
// inside a job name can still forge a whole record: this output does not escape
// it, so that cannot be detected here.
func parseJobs(out string) []api.Job {
	var jobs []api.Job
	refs := 0
	for line := range strings.Lines(out) {
		job, ok := parseJob(strings.TrimRight(line, "\r\n"))
		if ok && refs+len(job.GPUs) <= maxRefs {
			refs += len(job.GPUs)
			jobs = append(jobs, job)
		}
	}
	return jobs
}

func parseJob(line string) (api.Job, bool) {
	m := jobStart.FindStringSubmatch(line)
	state, ok1 := field(line, "JobState")
	team, ok2 := field(line, "Account")
	start, ok3 := field(line, "StartTime")
	if m == nil || !ok1 || !ok2 || !ok3 || state != "RUNNING" {
		return api.Job{}, false
	}
	job := api.Job{ID: m[1], Team: team}
	if m[2] != "" {
		job.ID = m[2] + "_" + m[3] // as squeue shows array tasks
	}
	if team == "(null)" {
		job.Team = ""
	}
	var err error
	job.Start, err = time.ParseInLocation("2006-01-02T15:04:05", start, time.Local)
	if err != nil || len(job.ID) > maxName || len(job.Team) > maxName {
		return api.Job{}, false
	}

	// The per-node lines follow the real StartTime and end before the paths.
	_, rest, _ := strings.Cut(line, " StartTime=")
	rest, _, _ = strings.Cut(rest, " Command=")
	rest, _, _ = strings.Cut(rest, " WorkDir=")
	seen := map[api.GPURef]bool{}
	for _, d := range detail.FindAllStringSubmatch(rest, -1) {
		var indexes []int
		for _, g := range gpuGRES.FindAllStringSubmatch(d[2], -1) {
			list, ok := expandRange(g[1], maxIndex+1)
			if !ok {
				return api.Job{}, false
			}
			for _, s := range list {
				i, _ := strconv.Atoi(s)
				if i > maxIndex {
					return api.Job{}, false
				}
				indexes = append(indexes, i)
			}
		}
		if len(indexes) == 0 {
			continue
		}
		nodes, ok := expandHosts(d[1])
		if !ok {
			return api.Job{}, false
		}
		for _, node := range nodes {
			for _, i := range indexes {
				ref := api.GPURef{Node: node, Index: i}
				if !seen[ref] {
					if len(job.GPUs) >= maxRefs {
						return api.Job{}, false
					}
					seen[ref] = true
					job.GPUs = append(job.GPUs, ref)
				}
			}
		}
	}
	return job, len(job.GPUs) > 0
}

// field returns the value of a key that appears exactly once in the line.
func field(line, key string) (string, bool) {
	key = " " + key + "="
	if strings.Count(line, key) != 1 {
		return "", false
	}
	_, v, _ := strings.Cut(line, key)
	v, _, _ = strings.Cut(v, " ")
	return v, v != ""
}

// expandRange turns "01-03,7" into 01, 02, 03, 7, keeping zero padding.
func expandRange(s string, limit int) ([]string, bool) {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		a, err1 := strconv.ParseUint(lo, 10, 32)
		b, err2 := strconv.ParseUint(hi, 10, 32)
		if err1 != nil || err2 != nil || len(lo) > 10 || b < a || b-a >= uint64(limit-len(out)) {
			return nil, false
		}
		for n := a; n <= b; n++ {
			v := strconv.FormatUint(n, 10)
			if pad := len(lo) - len(v); pad > 0 {
				v = strings.Repeat("0", pad) + v
			}
			out = append(out, v)
		}
	}
	return out, true
}

// expandHosts turns a Slurm hostlist such as "gpu[01-03,7],big1" into names.
func expandHosts(list string) ([]string, bool) {
	var out []string
	depth, from := 0, 0
	for i := 0; i <= len(list); i++ {
		switch {
		case i < len(list) && list[i] == '[':
			depth++
		case i < len(list) && list[i] == ']':
			depth--
		case i == len(list) || list[i] == ',' && depth == 0:
			names, ok := expandHost(list[from:i], maxNodes-len(out))
			if !ok {
				return nil, false
			}
			out = append(out, names...)
			from = i + 1
		}
	}
	return out, true
}

// expandHost expands the bracket groups of one hostlist entry.
func expandHost(s string, limit int) ([]string, bool) {
	// Longer than any real entry; also bounds the number of bracket groups.
	if len(s) > 4*maxName || strings.Count(s, "[") > 4 {
		return nil, false
	}
	head, rest, bracket := strings.Cut(s, "[")
	if !bracket {
		return []string{s}, limit > 0 && checkNode(s) == nil
	}
	body, tail, closed := strings.Cut(rest, "]")
	if !closed {
		return nil, false
	}
	numbers, ok := expandRange(body, limit)
	if !ok {
		return nil, false
	}
	var out []string
	for _, n := range numbers {
		names, ok := expandHost(head+n+tail, limit-len(out))
		if !ok {
			return nil, false
		}
		out = append(out, names...)
	}
	return out, true
}
