# Read build metadata before copying a supplied release into a test fixture.
# Callers compare the checksum inside the container before exercising the CLI.
function Get-ReleaseBinary([string]$Path) {
    if ([string]::IsNullOrWhiteSpace($Path)) { throw 'Supply an explicit local Pressprout executable.' }
    $file = Get-Item -LiteralPath $Path -ErrorAction Stop
    if ($file -isnot [IO.FileInfo]) { throw 'The supplied release binary must be a local file.' }
    $metadata = (go version -m $file.FullName) -join "`n"
    if ($LASTEXITCODE -ne 0 -or $metadata -notmatch '(?m)^\s+path\s+github.com/RCooLeR/Pressprout/cmd/pressprout\s*$' -or
        $metadata -notmatch '(?m)^\s+build\s+GOOS=linux\s*$') {
        throw 'The supplied binary must be a Linux Pressprout CLI with Go build metadata.'
    }
    [pscustomobject]@{Path=$file.FullName; Metadata=$metadata; Hash=(Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()}
}
