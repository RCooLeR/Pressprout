param(
    [ValidateSet("antigravity", "claude", "codex")]
    [string[]]$Targets = @("antigravity", "claude", "codex")
)

$ErrorActionPreference = "Stop"

$SourceRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$SkillNames = @(
    "pressprout-mcp-operator",
    "pressprout-theme-dev",
    "pressprout-module-dev",
    "pressprout-site-architect"
)

function Copy-SkillFolder {
    param(
        [string]$SkillName,
        [string]$DestParent
    )
    $src = Join-Path $SourceRoot $SkillName
    $dst = Join-Path $DestParent $SkillName
    if (Test-Path $dst) {
        Remove-Item -Path $dst -Recurse -Force
    }
    New-Item -ItemType Directory -Path $DestParent -Force | Out-Null
    Copy-Item -Path $src -Destination $dst -Recurse -Force
    ConvertTo-Lf -Path $dst
}

# Windows checkouts hold CRLF; agents parse SKILL.md frontmatter, so installed copies use LF.
function ConvertTo-Lf {
    param([string]$Path)
    $utf8 = New-Object System.Text.UTF8Encoding $false
    Get-ChildItem -Path $Path -Recurse -File -Include *.md, *.json | ForEach-Object {
        $text = [System.IO.File]::ReadAllText($_.FullName)
        [System.IO.File]::WriteAllText($_.FullName, $text.Replace("`r`n", "`n"), $utf8)
    }
}

foreach ($target in $Targets) {
    switch ($target) {
        "antigravity" {
            $pluginDir = Join-Path $env:USERPROFILE ".gemini\config\plugins\pressprout"
            $skillsDir = Join-Path $pluginDir "skills"
            New-Item -ItemType Directory -Path $skillsDir -Force | Out-Null
            Copy-Item -Path (Join-Path $SourceRoot "plugin.json") -Destination (Join-Path $pluginDir "plugin.json") -Force
            Copy-Item -Path (Join-Path $SourceRoot "README.md") -Destination (Join-Path $pluginDir "README.md") -Force
            ConvertTo-Lf -Path (Join-Path $pluginDir "plugin.json")
            ConvertTo-Lf -Path (Join-Path $pluginDir "README.md")
            foreach ($name in $SkillNames) {
                Copy-SkillFolder -SkillName $name -DestParent $skillsDir
            }
            Write-Host "[antigravity] Installed plugin to $pluginDir"
        }
        "claude" {
            $skillsDir = Join-Path $env:USERPROFILE ".claude\skills"
            foreach ($name in $SkillNames) {
                Copy-SkillFolder -SkillName $name -DestParent $skillsDir
            }
            Write-Host "[claude] Installed $($SkillNames.Count) skills to $skillsDir"
        }
        "codex" {
            $skillsDir = Join-Path $env:USERPROFILE ".codex\skills"
            foreach ($name in $SkillNames) {
                Copy-SkillFolder -SkillName $name -DestParent $skillsDir
            }
            Write-Host "[codex] Installed $($SkillNames.Count) skills to $skillsDir"
        }
    }
}
