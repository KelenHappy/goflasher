# Windows PowerShell counterpart of dev.sh; see that file for usage.
#   .\packaging\dev\dev.ps1 [check|test|race|gui|build-linux|build-windows|all|release]
#   .\packaging\dev\dev.ps1 run COMMAND [ARG...]
#   .\packaging\dev\dev.ps1 shell
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$goVersion = (Select-String -Path (Join-Path $root 'go.mod') -Pattern '^go (\S+)').Matches[0].Groups[1].Value
$image = "localhost/goflasher-dev:go$goVersion"
# Every layer is cached, so this is a no-op unless the toolchain changed.
podman build --quiet --build-arg "GO_VERSION=$goVersion" --tag $image --file (Join-Path $PSScriptRoot 'Containerfile') $PSScriptRoot | Out-Null
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$options = @('run', '--rm', '--security-opt', 'label=disable',
  '--volume', "${root}:/src",
  '--volume', 'goflasher-gomod:/go/pkg/mod',
  '--volume', 'goflasher-gocache:/cache/go-build')
$tasks = @($args)
if ($tasks.Count -eq 0) { $tasks = @('all') }
switch ($tasks[0]) {
  'shell' { $options += '-it'; $command = @('bash') }
  'run' { $command = @($tasks | Select-Object -Skip 1) }
  default { $command = @('bash', 'packaging/dev/tasks.sh') + $tasks }
}
# No --privileged and no device passthrough: containers never see USB media.
podman @options $image @command
exit $LASTEXITCODE
