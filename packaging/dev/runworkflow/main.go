// Command runworkflow runs the `run:` steps of one GitHub Actions job inside
// the dev container; see packaging/dev/release.sh. The commands are read from
// the workflow file itself, so a rehearsal cannot drift from what GitHub runs.
package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var errUsage = errors.New("usage: go run ./packaging/dev/runworkflow WORKFLOW JOB VERSION [STEP...]")

type workflow struct {
	Jobs map[string]job `yaml:"jobs"`
}

type job struct {
	Env   map[string]string `yaml:"env"`
	Steps []step            `yaml:"steps"`
}

type step struct {
	Name  string            `yaml:"name"`
	If    string            `yaml:"if"`
	Uses  string            `yaml:"uses"`
	Run   string            `yaml:"run"`
	Shell string            `yaml:"shell"`
	Env   map[string]string `yaml:"env"`
	With  map[string]string `yaml:"with"`
}

func (s step) isUpload() bool { return strings.HasPrefix(s.Uses, "actions/upload-artifact@") }

func (s step) title() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Uses
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "runworkflow:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 3 {
		return errUsage
	}
	path, jobName, version, wanted := args[0], args[1], args[2], args[3:]
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var w workflow
	if err := yaml.Unmarshal(data, &w); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	j, ok := w.Jobs[jobName]
	if !ok {
		return fmt.Errorf("%s has no job %q", path, jobName)
	}
	steps, err := j.selectSteps(wanted)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	workspace, err := os.Getwd()
	if err != nil {
		return err
	}
	r := runner{
		contexts: map[string]string{
			"github.workspace":  workspace,
			"github.event_name": "workflow_dispatch",
			"github.ref_name":   version,
			"inputs.version":    version,
		},
		env: map[string]string{},
	}
	if r.env, err = r.withEnv(j.Env); err != nil {
		return err
	}
	for _, s := range steps {
		if err := r.runStep(s); err != nil {
			return fmt.Errorf("%s: step %q: %w", jobName, s.title(), err)
		}
	}
	return nil
}

// selectSteps returns the named steps plus artifact uploads, or every step
// when no name is given. A renamed step is an error, not a silent omission.
func (j job) selectSteps(wanted []string) ([]step, error) {
	if len(wanted) == 0 {
		return j.Steps, nil
	}
	for _, name := range wanted {
		if !slices.ContainsFunc(j.Steps, func(s step) bool { return s.Name == name }) {
			return nil, fmt.Errorf("no step named %q", name)
		}
	}
	var selected []step
	for _, s := range j.Steps {
		if s.isUpload() || slices.Contains(wanted, s.Name) {
			selected = append(selected, s)
		}
	}
	return selected, nil
}

// runner holds the state that persists between the steps of a job.
type runner struct {
	contexts map[string]string // expression contexts other than env
	env      map[string]string // job env plus what steps wrote to GITHUB_ENV
}

func (r runner) withEnv(additions map[string]string) (map[string]string, error) {
	merged := maps.Clone(r.env)
	for name, value := range additions {
		expanded, err := r.expand(value)
		if err != nil {
			return nil, err
		}
		merged[name] = expanded
	}
	return merged, nil
}

func (r runner) runStep(s step) error {
	enabled := true
	if s.If != "" {
		value, err := r.evaluate(strings.TrimSuffix(strings.TrimPrefix(s.If, "${{"), "}}"))
		if err != nil {
			return err
		}
		enabled = truthy(value)
	}
	if !enabled || (s.Run == "" && !s.isUpload()) {
		fmt.Println("-- skipped:", s.title())
		return nil
	}
	fmt.Println("--", s.title())
	if s.isUpload() {
		return r.checkUpload(s)
	}
	return r.runScript(s)
}

// checkUpload stands in for upload-artifact, which exists only on GitHub: it
// checks that every file the step would upload was built.
func (r runner) checkUpload(s step) error {
	paths, err := r.expand(s.With["path"])
	if err != nil {
		return err
	}
	for _, pattern := range strings.Fields(paths) {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			return fmt.Errorf("artifact to upload is missing: %s", pattern)
		}
		fmt.Println("   present:", strings.Join(matches, " "))
	}
	return nil
}

func (r runner) runScript(s step) error {
	script, err := r.expand(s.Run)
	if err != nil {
		return err
	}
	env, err := r.withEnv(s.Env)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "runworkflow-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	scriptPath, exported := filepath.Join(work, "step.sh"), filepath.Join(work, "env")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(exported, nil, 0o600); err != nil {
		return err
	}
	// GitHub adds pipefail only when a step names bash explicitly.
	args := []string{"-e", scriptPath}
	if s.Shell == "bash" {
		args = []string{"--noprofile", "--norc", "-e", "-o", "pipefail", scriptPath}
	}
	cmd := exec.Command("bash", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Env = append(cmd.Env, "GITHUB_ENV="+exported)
	if err := cmd.Run(); err != nil {
		return err
	}
	return r.importEnv(exported)
}

// importEnv applies the NAME=value lines a step wrote to GITHUB_ENV.
func (r runner) importEnv(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(data)) {
		name, value, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
		if !ok {
			return fmt.Errorf("unsupported GITHUB_ENV line: %q", line)
		}
		r.env[name] = value
	}
	return nil
}
