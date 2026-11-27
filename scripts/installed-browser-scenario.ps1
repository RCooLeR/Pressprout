# These reader journeys start from site init. A seeded editorial desk cannot
# verify empty archives, installation-owned IDs or the first operator's password.
function Invoke-InstalledBrowserScenario([string]$Scenario) {
    $test = switch ($Scenario) {
        'first-site' { 'a fresh site publishes its first Post and Page and survives reinitialization' }
        'reading' { 'Reading settings routes readers by language and falls back from an unavailable page' }
        'posts-page' { 'Posts pages render paged local Posts and restore normal Page content when cleared' }
        'syndication' { 'Reading feed settings change RSS and Atom independently of article archives' }
    }
    function Invoke-InstalledBrowserTest([string]$Phase) {
        $pattern = '^' + [regex]::Escape($test) + '$'
        $report = Join-Path $run ("$Scenario-$Phase.tap")
        node --test --test-reporter=tap "--test-name-pattern=$pattern" admin/test/editorial.mjs | Tee-Object -FilePath $report
        if ($LASTEXITCODE -ne 0 -or -not (Select-String -Quiet -LiteralPath $report -Pattern '^# pass 1$')) {
            throw "Expected one passing installed-site test. See $report."
        }
    }

    $init = @('site','init','--username','first-operator','--password-file')
    $installation = (Invoke-Pressprout ($init + '/tmp/browser.password')) | ConvertFrom-Json
    $env:PRESSPROUT_BROWSER_FIXTURE_CONTAINER = $container
    $env:PRESSPROUT_BROWSER_FIXTURE_SITE = $installation.site_id
    switch ($Scenario) {
        'reading' {
            Invoke-Pressprout @('user','create','--site-id',$installation.site_id,'--username','first-site-editor',
                '--role','editor','--password-file','/tmp/browser.password') | Out-Null
            $env:PRESSPROUT_BROWSER_READING = '1'
        }
        'posts-page' { $env:PRESSPROUT_BROWSER_POSTS_PAGE = '1' }
        'syndication' { $env:PRESSPROUT_BROWSER_SYNDICATION = '1' }
        'first-site' {
            '{"description":"Community workshop and garden news."}' |
                docker exec -i $container sh -ec 'cat > /tmp/first-site-seo.json'
            if ($LASTEXITCODE -ne 0) { throw 'Could not write the first-site SEO settings.' }
            Invoke-Pressprout @('seo','set','--site-id',$installation.site_id,'--expected-version','0','--file','/tmp/first-site-seo.json') | Out-Null
            $env:PRESSPROUT_BROWSER_FIRST_SITE = 'initial'
        }
    }
    # Omitting site and host overrides tests the same default selection as an operator's installation.
    Start-BrowserServer
    Invoke-InstalledBrowserTest 'initial'
    if ($Scenario -ne 'first-site') { return }

    docker exec $container sh -ec 'pid=$(cat /tmp/browser-server.pid); kill -TERM "$pid"; i=0; while kill -0 "$pid" 2>/dev/null; do i=$((i+1)); test "$i" -le 100; sleep 0.1; done'
    if ($LASTEXITCODE -ne 0) { throw 'The disposable web service did not stop before reinitialization.' }
    $otherPassword = Join-Path $run 'reinit.password'
    try {
        [IO.File]::WriteAllText($otherPassword, [guid]::NewGuid().ToString('N'))
        docker cp $otherPassword ($container + ':/tmp/reinit.password')
        if ($LASTEXITCODE -ne 0) { throw 'Could not stage the second initialization credential.' }
        $existing = (Invoke-Pressprout ($init + '/tmp/reinit.password')) | ConvertFrom-Json
        foreach ($key in 'site_id','host_id','post_type_id','page_type_id') {
            if (-not $installation.$key -or $existing.$key -ne $installation.$key) {
                throw "Reinitialization changed $key."
            }
        }
        $env:PRESSPROUT_BROWSER_FIRST_SITE_OTHER_PASSWORD_FILE = $otherPassword
        $env:PRESSPROUT_BROWSER_FIRST_SITE = 'restarted'
        Start-BrowserServer
        Invoke-InstalledBrowserTest 'restarted'
    } finally {
        if (Test-Path -LiteralPath $otherPassword) { Remove-Item -LiteralPath $otherPassword }
    }
}
