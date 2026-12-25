package installer_test

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/goflasher/goflasher/internal/image"
	"github.com/goflasher/goflasher/internal/installer"
	installeriso "github.com/goflasher/goflasher/internal/installer/iso"
	"github.com/goflasher/goflasher/internal/verify"
)

func TestAuthorizedWindowsEvaluationISO(t *testing.T) {
	isoPath := os.Getenv("GOFLASHER_WINDOWS_EVAL_ISO")
	if isoPath == "" {
		t.Skip("GOFLASHER_WINDOWS_EVAL_ISO is not provisioned by an authorized source")
	}
	input := openEvaluationISO(t, isoPath)
	splitter := installer.NewNativeWIMSplitter()
	targetSize := evaluationTargetSize(t)
	input.Options = installer.PlanOptions{SourceIdentity: "authorized-evaluation", TargetSize: targetSize, TemporarySpace: targetSize, SplitPreflight: splitter.Preflight}
	plan, err := installer.NewBuildPlan(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	target := newEvaluationTarget(t, targetSize)
	result, err := (installer.Executor{Splitter: splitter}).Execute(context.Background(), plan, input.Source, target)
	if err != nil || !result.Complete {
		t.Fatalf("execution complete=%t error=%v", result.Complete, err)
	}
	verified, err := verify.VerifyInstaller(context.Background(), verify.RawTarget{Reader: target, Size: targetSize}, result.VerificationManifest, verify.InstallerOptions{SplitWIMPolicySize: plan.SplitWIMPolicySize(), RequireSplitWIM: plan.InstallStrategy() == installer.SplitWIM})
	if err != nil || verified.FilesVerified == 0 {
		t.Fatalf("verification=%+v error=%v", verified, err)
	}
}

// openEvaluationISO opens the Windows installer ISO at path for the duration
// of the test and returns the plan input describing it, without options.
func openEvaluationISO(t *testing.T, path string) installer.BuildPlanInput {
	t.Helper()
	info, err := image.Detect(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { info.CloseSource() })
	requireWindowsInstaller(t, info)
	r, size, lease, err := info.RetainedReaderAt()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := installeriso.New(r, size, lease)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	return installer.BuildPlanInput{Source: r, SourceSize: uint64(size), Manifest: fs.Manifest()}
}

func requireWindowsInstaller(t *testing.T, info image.Info) {
	t.Helper()
	kind, err := image.ClassifyContext(context.Background(), info)
	if err != nil || kind != image.WindowsInstallerISO {
		t.Fatalf("classification=%s error=%v", kind, err)
	}
}

// evaluationTargetSize is GOFLASHER_EVAL_USB_BYTES, or 16 GiB when unset.
func evaluationTargetSize(t *testing.T) uint64 {
	t.Helper()
	value := os.Getenv("GOFLASHER_EVAL_USB_BYTES")
	if value == "" {
		return 16 << 30
	}
	size, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return size
}

// newEvaluationTarget creates a disk image of size bytes that is removed when
// the test ends.
func newEvaluationTarget(t *testing.T, size uint64) *os.File {
	t.Helper()
	target, err := os.CreateTemp("", "goflasher-evaluation-usb-*.img")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		target.Close()
		os.Remove(target.Name())
	})
	if err := target.Truncate(int64(size)); err != nil {
		t.Fatal(err)
	}
	return target
}
