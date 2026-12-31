# Exercise the publishing desk in installed Chromium against loopback PostgreSQL.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$ArtifactDir,
    [ValidateSet('msedge', 'chrome', 'chromium')][string]$BrowserChannel = 'msedge',
    [string]$TestNamePattern,
    [switch]$BuiltinTheme,
    [string]$CandidateReleaseBinary,
    [ValidateSet('first-site','reading','posts-page','syndication')][string]$InstalledScenario
)

$ErrorActionPreference = 'Stop'
if ($InstalledScenario -and ($TestNamePattern -or $BuiltinTheme)) {
    throw 'InstalledScenario chooses its own test and uses the theme of a freshly initialized site.'
}
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$artifacts = [IO.Path]::GetFullPath($ArtifactDir)
$comparison = if ($IsWindows) { [StringComparison]::OrdinalIgnoreCase } else { [StringComparison]::Ordinal }
$repoPrefix = $repo.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
if ($artifacts.Equals($repo, $comparison) -or $artifacts.StartsWith($repoPrefix, $comparison)) {
    throw 'ArtifactDir must be outside the repository.'
}
$run = Join-Path $artifacts ('admin-browser-' + [guid]::NewGuid().ToString('N'))
$passwordFile = Join-Path $run 'disposable-account.password'
$binary = Join-Path $run 'pressprout'
$candidate = $null
if ($PSBoundParameters.ContainsKey('CandidateReleaseBinary')) {
    . (Join-Path $PSScriptRoot 'release-binary.ps1')
    $candidate = Get-ReleaseBinary $CandidateReleaseBinary
    $binary = $candidate.Path
}
$containerBinary = '/tmp/pressprout-browser'
$containerDSN = '/tmp/pressprout-browser.dsn'
$siteID = '019ac000-0000-7000-8000-000000000001'
$acfTypeID = '019ac000-0000-7000-8000-000000000070'
$container = $null
$keys = @('GOOS','GOARCH','CGO_ENABLED','POSTGRES_PASSWORD','PRESSPROUT_BROWSER_DISPOSABLE','PRESSPROUT_BROWSER_ADMIN_ORIGIN',
    'PRESSPROUT_BROWSER_PUBLIC_ORIGIN','PRESSPROUT_BROWSER_PREVIEW_ORIGIN','PRESSPROUT_BROWSER_PASSWORD_FILE','PRESSPROUT_BROWSER_CHANNEL',
    'PRESSPROUT_BROWSER_ATTRIBUTION','PRESSPROUT_BROWSER_FIXTURE_CONTAINER','PRESSPROUT_BROWSER_FIXTURE_SITE','PRESSPROUT_BROWSER_BUILTIN_THEME',
    'PRESSPROUT_BROWSER_FIRST_SITE','PRESSPROUT_BROWSER_FIRST_SITE_OTHER_PASSWORD_FILE','PRESSPROUT_BROWSER_READING',
    'PRESSPROUT_BROWSER_POSTS_PAGE','PRESSPROUT_BROWSER_SYNDICATION','PRESSPROUT_BROWSER_TEST_PATTERN')
$previous = @{}
foreach ($key in $keys) { $previous[$key] = [Environment]::GetEnvironmentVariable($key) }

function Invoke-Pressprout([string[]]$Arguments) {
    docker exec $container $containerBinary --engine postgres --dsn-file $containerDSN @Arguments
    if ($LASTEXITCODE -ne 0) { throw "Pressprout fixture command failed: $($Arguments[0])." }
}

function Start-BrowserServer([string[]]$SiteOptions = @()) {
    $serve = @('--themes-dir','/tmp/installed-themes','--trace-every','1',
        '--private-files-dir','/tmp/browser-media','--listen','0.0.0.0:8080','--ops-listen','127.0.0.1:8081',
        '--admin-origin',$env:PRESSPROUT_BROWSER_ADMIN_ORIGIN,'--public-origin',$env:PRESSPROUT_BROWSER_PUBLIC_ORIGIN,
        '--preview-origin',$env:PRESSPROUT_BROWSER_PREVIEW_ORIGIN) + $SiteOptions
    # exec preserves the PID so the first-install test can restart only the web service.
    docker exec --detach $container sh -c 'echo $$ > /tmp/browser-server.pid; exec /tmp/pressprout-browser --engine postgres --dsn-file /tmp/pressprout-browser.dsn serve "$@" >>/tmp/browser-server.log 2>&1' sh @serve
    if ($LASTEXITCODE -ne 0) { throw 'Could not start the disposable app.' }
    $deadline = [datetime]::UtcNow.AddSeconds(20)
    do {
        docker exec $container $containerBinary healthcheck --url 'http://127.0.0.1:8081/readyz' *> $null
        if ($LASTEXITCODE -eq 0) { return }
        if ([datetime]::UtcNow -ge $deadline) { throw "Pressprout did not become ready. See logs under $run." }
        Start-Sleep -Milliseconds 200
    } while ($true)
}

Push-Location $repo
try {
    [void][IO.Directory]::CreateDirectory($run)
    if (-not $candidate) {
        npm run build --prefix admin
        if ($LASTEXITCODE -ne 0) { throw 'Admin build failed. Run npm ci --prefix admin first.' }
    }
    $env:GOARCH = docker version --format '{{.Server.Arch}}'
    if ($LASTEXITCODE -ne 0 -or $env:GOARCH -notin @('amd64','arm64')) { throw 'A local amd64 or arm64 Linux Docker server is required.' }
    $env:GOOS = 'linux'
    $env:CGO_ENABLED = '0'
    if ($candidate) {
        if ($candidate.Metadata -notmatch "(?m)^\s+build\s+GOARCH=$($env:GOARCH)\s*$") {
            throw 'The supplied release must match the Docker server architecture.'
        }
    } else {
        go build -o $binary ./cmd/pressprout
        if ($LASTEXITCODE -ne 0) { throw 'Pressprout build failed.' }
    }

    $env:POSTGRES_PASSWORD = [guid]::NewGuid().ToString('N')
    $container = docker run --rm --detach --publish '127.0.0.1::8080' -e POSTGRES_PASSWORD -e POSTGRES_DB=pressprout_browser postgres:17
    if ($LASTEXITCODE -ne 0 -or $container -notmatch '^[a-f0-9]{64}$') { throw 'Could not launch disposable PostgreSQL.' }
    $deadline = [datetime]::UtcNow.AddMinutes(2)
    do {
        docker exec $container pg_isready -q -h 127.0.0.1 -U postgres -d pressprout_browser *> $null
        if ($LASTEXITCODE -eq 0) { break }
        if ([datetime]::UtcNow -ge $deadline) { throw 'Disposable PostgreSQL did not become ready.' }
        Start-Sleep -Milliseconds 400
    } while ($true)
    $binding = docker port $container 8080/tcp
    if ($LASTEXITCODE -ne 0 -or $binding -notmatch '^127\.0\.0\.1:(\d+)$') { throw 'Disposable app is not loopback-bound.' }
    $port = $Matches[1]
    [IO.File]::WriteAllText($passwordFile, [guid]::NewGuid().ToString('N'))
    docker cp $binary "${container}:$containerBinary"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy the application binary.' }
    if ($candidate) {
        $checksum = docker exec $container sha256sum $containerBinary
        if ($LASTEXITCODE -ne 0 -or ($checksum -split '\s+')[0] -cne $candidate.Hash) {
            throw 'The fixture executable does not match the supplied release.'
        }
        Write-Output "Browser fixture release SHA-256 $($candidate.Hash)"
    }
    docker cp $passwordFile "${container}:/tmp/browser.password"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy the disposable password file.' }
    docker exec $container sh -ec 'umask 077; chmod 755 /tmp/pressprout-browser; printf "postgres://postgres:%s@127.0.0.1:5432/pressprout_browser?sslmode=disable" "$POSTGRES_PASSWORD" > /tmp/pressprout-browser.dsn; mkdir -p /tmp/browser-media /tmp/installed-themes'
    if ($LASTEXITCODE -ne 0) { throw 'Could not configure the disposable app.' }
    $env:PRESSPROUT_BROWSER_DISPOSABLE = '1'
    $env:PRESSPROUT_BROWSER_ADMIN_ORIGIN = "http://admin.localhost:$port"
    $env:PRESSPROUT_BROWSER_PUBLIC_ORIGIN = "http://public.localhost:$port"
    $env:PRESSPROUT_BROWSER_PREVIEW_ORIGIN = "http://preview.localhost:$port"
    $env:PRESSPROUT_BROWSER_PASSWORD_FILE = $passwordFile
    $env:PRESSPROUT_BROWSER_CHANNEL = $BrowserChannel
    if ($InstalledScenario) {
        . (Join-Path $PSScriptRoot 'installed-browser-scenario.ps1')
        Invoke-InstalledBrowserScenario $InstalledScenario
        return
    }

    docker cp testdata/resource-type.json "${container}:/tmp/resource-type.json"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy the content type fixture.' }
    docker cp testdata/wordpress/acf-nested.json "${container}:/tmp/acf-nested.json"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy the nested ACF fixture.' }
    docker cp testdata/public-form.json "${container}:/tmp/public-form.json"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy the public form fixture.' }
    docker cp themes "${container}:/tmp/theme-examples"
    if ($LASTEXITCODE -ne 0) { throw 'Could not copy example themes.' }
    Invoke-Pressprout @('migrate','--type-file','/tmp/resource-type.json')
    @{site_id = $siteID; type_id = '019ac000-0000-7000-8000-000000000071';
        namespace = 'library'; key = 'resource'; label = 'Resource'} |
        ConvertTo-Json -Compress | docker exec -i $container sh -ec 'cat > /tmp/summary-resource-type.json'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the Resource Summary type fixture.' }
    Invoke-Pressprout @('migrate','--type-file','/tmp/summary-resource-type.json')
    Invoke-Pressprout @('module','enable','--module','library.resource-tools')
    foreach ($example in @('archive-demo','archive-demo-child','layout-demo')) {
        Invoke-Pressprout @('theme','install','--themes-dir','/tmp/installed-themes','--source',"/tmp/theme-examples/$example")
    }
    if (-not $BuiltinTheme) {
        Invoke-Pressprout @('theme','activate','--themes-dir','/tmp/installed-themes','--site-id',$siteID,'--id','pressprout.layout-demo','--version','1.1.0','--expected-generation','0')
    }
    # Keep the compiled fixture in the disposable container and register it through the normal type path.
    docker exec $container sh -ec '"$@" > /tmp/acf-nested-type.json' sh $containerBinary import wordpress acf-schema --acf /tmp/acf-nested.json --site-id $siteID --type-id $acfTypeID --key field_report --label 'ACF field report' --emit definition
    if ($LASTEXITCODE -ne 0) { throw 'Could not compile the nested ACF fixture.' }
    Invoke-Pressprout @('migrate','--type-file','/tmp/acf-nested-type.json')
    Invoke-Pressprout @('form','set','--site-id',$siteID,'--file','/tmp/public-form.json','--expected-version','0')
    Invoke-Pressprout @('user','bootstrap','--site-id',$siteID,'--username','browser-admin','--password-file','/tmp/browser.password')
    # Independent admin sessions for the taxonomy and term navigation scenarios.
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-taxonomy-admin','--role','admin','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-editor','--role','editor','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-publisher','--role','publisher','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('role','set','--site-id',$siteID,'--role','custom:projection-publisher','--label','Projection publisher',
        '--expected-version','0','--capability','content','--capability','seo','--capability','publish')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-projection-publisher',
        '--role','custom:projection-publisher','--password-file','/tmp/browser.password')
    # Writes content and SEO without the media capability, so it sees only images shared with editors.
    Invoke-Pressprout @('role','set','--site-id',$siteID,'--role','custom:writer','--label','Writer',
        '--expected-version','0','--capability','content','--capability','seo')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-writer',
        '--role','custom:writer','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-local-editor','--role','editor','--locale','uk','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-gallery-admin','--role','admin','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-gallery-editor','--role','custom:writer','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-mail-admin','--role','admin','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-mail-editor','--role','editor','--password-file','/tmp/browser.password')

    # Record the state left when SMTP acknowledgement was lost. No relay is needed.
    $mailFixture = @"
INSERT INTO mail_intents (site_id, mail_id, key_digest, fingerprint, sender, recipient, subject, message_body,
    locale, template_version, initiating_action, created_at, retain_until, available_at,
    state, attempts, retry_base, submission_started, outcome_code)
VALUES ('$siteID', '019ac000-0000-7000-8000-000000000086', repeat('1', 64), repeat('2', 64),
    'sender-fixture@example.org', 'recipient-fixture@example.org', 'Disposable mail subject', 'Disposable private mail body',
    'en', '1', 'browser.fixture', now() - interval '2 minutes', now() + interval '7 days', now(),
    'unknown', 1, 0, false, 'smtp_ack_lost');
INSERT INTO mail_attempts (site_id, mail_id, attempt, started_at, finished_at, outcome, outcome_code, connection_key)
VALUES ('$siteID', '019ac000-0000-7000-8000-000000000086', 1, now() - interval '1 minute', now(),
    'unknown', 'smtp_ack_lost', 'primary');
"@
    $mailFixture | docker exec -i $container psql -U postgres -d pressprout_browser -q -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'Could not seed the unknown mail fixture.' }

    # Import two revisions through the CLI so the desk reads actual stored attribution.
    $accounts = @{}
    $accountRows = "SELECT username,user_id FROM site_users WHERE site_id='$siteID' AND username IN ('browser-admin','browser-editor','browser-publisher')" |
        docker exec -i $container psql -U postgres -d pressprout_browser -Atq -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'Could not inspect fixture attribution accounts.' }
    foreach ($row in $accountRows) {
        $name, $id = $row.Split('|', 2)
        if ($id -notmatch '^[a-f0-9-]{36}$') { throw 'Could not read a fixture account ID.' }
        $accounts[$name] = $id
    }
    if ($accounts.Count -ne 3) { throw 'Fixture attribution accounts are incomplete.' }
    $attribution = @{
        original = @{author_id = $accounts['browser-editor']; published_at = '2026-01-02T10:00:00Z'}
        corrected = @{author_id = $accounts['browser-publisher']; published_at = '2019-08-17T04:20:00Z'}
        title = 'Imported attribution corrected'
    }
    $attributionMapping = @{
        source_key = 'browser-wordpress-attribution'
        types = @{post = @{type_id = '019ac000-0000-7000-8000-000000000007'; locale = 'en'}}
        authors = @{'fixture-author' = $attribution.original.author_id; 'corrected-author' = $attribution.corrected.author_id}
    }
    ($attributionMapping | ConvertTo-Json -Compress -Depth 5) | docker exec -i $container sh -ec 'cat > /tmp/browser-attribution-map.json'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the attribution fixture mapping.' }
    $attributionWXR = Get-Content -Raw testdata/wordpress/export.xml
    $attributionArgs = @('import','wordpress','apply','--wxr','/tmp/browser-attribution.xml','--mapping','/tmp/browser-attribution-map.json',
        '--site-id',$siteID,'--actor-id',$accounts['browser-admin'])
    $attributionWXR | docker exec -i $container sh -ec 'cat > /tmp/browser-attribution.xml'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the initial attribution WXR.' }
    Invoke-Pressprout $attributionArgs
    $attributionWXR.Replace('Library opening', $attribution.title).Replace('fixture-author', 'corrected-author').
        Replace('2026-01-02 10:00:00', '2019-08-17 04:20:00') | docker exec -i $container sh -ec 'cat > /tmp/browser-attribution.xml'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the corrected attribution WXR.' }
    Invoke-Pressprout $attributionArgs
    $env:PRESSPROUT_BROWSER_ATTRIBUTION = $attribution | ConvertTo-Json -Compress -Depth 5

    Invoke-Pressprout @('role','set','--site-id',$siteID,'--role','custom:discussion-moderator','--label','Discussion moderator',
        '--expected-version','0','--capability','publish','--capability','discussion')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-discussion-moderator',
        '--role','custom:discussion-moderator','--locale','en','--password-file','/tmp/browser.password')
    Invoke-Pressprout @('user','create','--site-id',$siteID,'--username','browser-discussion-editor',
        '--role','editor','--locale','en','--password-file','/tmp/browser.password')
    $discussionMapping = @{
        source_key = 'browser-wordpress-discussion'
        types = @{post = @{type_id = '019ac000-0000-7000-8000-000000000007'; locale = 'en'}}
    }
    ($discussionMapping | ConvertTo-Json -Compress -Depth 5) | docker exec -i $container sh -ec 'cat > /tmp/browser-discussion-map.json'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the discussion fixture mapping.' }
    $discussionComments = @'
<wp:comment>
  <wp:comment_id>205</wp:comment_id><wp:comment_author>Discussion parent</wp:comment_author>
  <wp:comment_date_gmt>2020-02-02 08:00:00</wp:comment_date_gmt><wp:comment_approved>1</wp:comment_approved>
  <wp:comment_type>comment</wp:comment_type><wp:comment_parent>0</wp:comment_parent>
  <wp:comment_content>Opening hours question.</wp:comment_content>
</wp:comment>
<wp:comment>
  <wp:comment_id>206</wp:comment_id><wp:comment_author>Discussion reply</wp:comment_author>
  <wp:comment_date_gmt>2020-02-02 09:00:00</wp:comment_date_gmt><wp:comment_approved>0</wp:comment_approved>
  <wp:comment_type>pingback</wp:comment_type><wp:comment_parent>205</wp:comment_parent>
  <wp:comment_content><![CDATA[<strong data-discussion-fixture="text">Imported markup</strong>]]></wp:comment_content>
</wp:comment>
'@
    foreach ($i in 207..226) {
        $discussionComments += @"
<wp:comment>
  <wp:comment_id>$i</wp:comment_id><wp:comment_author>Discussion backlog $i</wp:comment_author>
  <wp:comment_date_gmt>2020-02-01 08:00:00</wp:comment_date_gmt><wp:comment_approved>0</wp:comment_approved>
  <wp:comment_parent>0</wp:comment_parent>
  <wp:comment_content>Older pending comment $i.</wp:comment_content>
</wp:comment>
"@
    }
    $oldComment = '<wp:comment><wp:comment_id>204</wp:comment_id><wp:comment_content>Unsupported comment</wp:comment_content></wp:comment>'
    $attributionWXR.Replace('Library opening', 'Imported discussion browser fixture').Replace('library-opening', 'discussion-fixture').
        Replace($oldComment, $discussionComments) | docker exec -i $container sh -ec 'cat > /tmp/browser-discussion.xml'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the discussion WXR fixture.' }
    Invoke-Pressprout @('import','wordpress','apply','--wxr','/tmp/browser-discussion.xml','--mapping','/tmp/browser-discussion-map.json',
        '--site-id',$siteID,'--actor-id',$accounts['browser-admin'])
    Invoke-Pressprout @('import','wordpress','discussion','--wxr','/tmp/browser-discussion.xml',
        '--apply','--site-id',$siteID,'--source-key',$discussionMapping.source_key)

    # Seed a saved image block with extension data the visual controls cannot represent.
    $imageDraft = @'
{"site_id":"019ac000-0000-7000-8000-000000000001","type_id":"019ac000-0000-7000-8000-000000000007","content_id":"019ac000-0000-7000-8000-000000000081","owner_id":"019ac000-0000-7000-8000-000000000082","editor_id":"019ac000-0000-7000-8000-000000000082","locale":"en","title":"Field guide illustrations","slug":"field-guide-illustrations","body":[]}
'@
    $imageDraft | docker exec -i $container sh -ec 'cat > /tmp/image-extension-draft.json'
    if ($LASTEXITCODE -ne 0) { throw 'Could not write the image fixture input.' }
    Invoke-Pressprout @('content','create','--file','/tmp/image-extension-draft.json')
    $imageBody = @'
UPDATE article_revisions
SET body=$body${"format":"pressprout.blocks","version":1,"blocks":[{"type":"core.image","version":1,"id":"019ac000-0000-7000-8000-000000000083","attrs":{"vendor":{"decimal":1e-350,"sequence":9007199254740993},"version_id":"019ac000-0000-7000-8000-000000000084"},"extension_mode":"opaque"},{"id":"019ac000-0000-7000-8000-000000000085","type":"core.paragraph","version":1,"attrs":{"text":"Original paragraph"}}]}$body$
WHERE content_id='019ac000-0000-7000-8000-000000000081' AND revision=1
RETURNING content_id;
'@
    $imagePatched = $imageBody | docker exec -i $container psql -U postgres -d pressprout_browser -Atq -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0 -or $imagePatched -ne '019ac000-0000-7000-8000-000000000081') { throw 'Could not seed the first revision with the image block with extension data.' }

    $env:PRESSPROUT_BROWSER_FIXTURE_CONTAINER = $container
    $env:PRESSPROUT_BROWSER_FIXTURE_SITE = $siteID
    $env:PRESSPROUT_BROWSER_BUILTIN_THEME = if ($BuiltinTheme) { '1' } else { '0' }
    # The seeded site's main garden is created by the content/type commands.
    # Use its real host rather than an unrelated fixed UUID for default API scope.
    $hostID = "SELECT garden_id FROM gardens WHERE site_id='$siteID' AND main_slot=1;" |
        docker exec -i $container psql -U postgres -d pressprout_browser -Atq -v ON_ERROR_STOP=1
    $parsedHost = [guid]::Empty
    if ($LASTEXITCODE -ne 0 -or -not [guid]::TryParse([string]$hostID, [ref]$parsedHost) -or $parsedHost -eq [guid]::Empty) {
        throw 'Could not resolve the disposable fixture main garden.'
    }
    Start-BrowserServer @('--site-id',$siteID,'--host-id',$parsedHost.ToString())
    $env:PRESSPROUT_BROWSER_TEST_PATTERN = $TestNamePattern
    npm run test:browser --prefix admin
    if ($LASTEXITCODE -ne 0) { throw "Browser acceptance failed. See server logs under $run." }
} finally {
    if ($container -match '^[a-f0-9]{64}$') {
        docker cp "${container}:/tmp/browser-server.log" (Join-Path $run 'server.log') *> $null
        docker stop -t 3 $container | Out-Null
    }
    if (Test-Path -LiteralPath $passwordFile) { Remove-Item -LiteralPath $passwordFile }
    foreach ($key in $keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key]) }
    Pop-Location
}
