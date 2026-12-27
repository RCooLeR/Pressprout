# Live storage contracts on the fixed pressprout-engines database stack (test-engines.compose.yaml),
# including real dump/restore. Test binaries are built in the devhelper stack's dev container (on CI,
# with the runner's own Go).
[CmdletBinding()]
param(
    [ValidateSet('postgres','mysql','mariadb')]
    [string[]]$Engine = @('postgres','mysql','mariadb'),
    [ValidateSet('floor','current')]
    [string]$Line = 'floor',
    [string]$PreviousReleaseBinary,
    [string]$CandidateReleaseBinary,
    [switch]$SameSchemaRelease,
    [switch]$ThemeReleaseRehearsal,
    [ValidateRange(0,1000000)]
    [int]$ScaleItems = 0,
    [ValidateSet(5,100)]
    [int]$ScaleTypes = 5,
    [switch]$ProfileMySQLWrites,
    [switch]$EnforceWriteBudgets,
    [ValidatePattern('^Test[A-Za-z0-9]+$')]
    [string[]]$UpgradeContract = @('TestStorageUpgradePlan','TestUpgradePlanTrailingSlashNotice','TestStorageRestoreGuard','TestStorageRestoreFinish','TestStorageModuleMigrations'),
    [switch]$RestoredOnly,
    [switch]$BackupOnly,
    [switch]$DiscussionFeedOnly,
    [switch]$AccountRecoveryOnly,
    [switch]$ThemeManagementOnly,
    [switch]$ThemeExamplesOnly,
    [switch]$NetworkOnly,
    [switch]$SearchSettingsOnly,
    [switch]$BuiltinModulesOnly,
    [ValidateSet('all','announcements','analytics')]
    [string]$BuiltinModulesPart = 'all',
    [switch]$MeasurementOnly,
    [ValidateSet('all','storage','host','public-backup')]
    [string]$MeasurementPart = 'all',
    [switch]$DocumentationImportOnly,
    [switch]$RepositoryContentPackagesOnly,
    [ValidateSet('all','storage','adapters','upgrade','races','large','remaining')]
    [string]$RepositoryContentPackagesPart = 'all',
    [switch]$ContentPackageTranslationsOnly,
    [ValidateSet('all','storage','adapters','retirement')]
    [string]$ContentPackageTranslationsPart = 'all',
    [switch]$ModuleManagementOnly,
    [switch]$CommerceQuotesOnly,
    [switch]$CommerceOrdersOnly,
    [switch]$PersonalKeysOnly,
    [ValidateSet('all','authority','remaining')]
    [string]$PersonalKeysPart = 'all',
    [switch]$EditorialAuthorityOnly,
    [ValidateSet('all','storage','http')]
    [string]$EditorialAuthorityPart = 'all',
    [switch]$AdminExtensionOnly,
    [switch]$RemoteMCPOnly,
    [switch]$MCPSharedDraftsOnly,
    [ValidateSet('all','storage','app','remaining')]
    [string]$MCPSharedDraftsPart='all',
    [ValidateSet('TestEditorialHistoryRestoreSource','TestRemoteMCPHistoryProtocolContract','TestPersonalKeyHTTPContract','TestAnalyticsOperationsContract','TestAnalyticsOperationsRestoreSource','TestAnalyticsHTTPContract','TestAnalyticsOperationsMCPContract')]
    [string[]]$MCPSharedDraftsContract = @(),
    [switch]$SearchLanguagesOnly,
    [switch]$PublicContentOnly,
    [switch]$CrawlerReadinessOnly,
    [switch]$PublicDocumentationOnly,
    [switch]$MailRoutesOnly,
    [switch]$MailTemplatesOnly,
    [switch]$UpgradePlanOnly,
    [switch]$PublicAggregateViewsOnly,
    [switch]$PostmarkGuardOnly,
    [switch]$MailgunOnly,
    [switch]$SendGridOnly,
    [switch]$ResponsiveImagesOnly,
    [switch]$SVGMediaOnly,
    [switch]$VideoMediaOnly,
    [ValidateSet('TestMediaReferenceDraftContract','TestInlineImageRevisionContract','TestEditorialMediaContract','TestMediaLibraryContract','TestTypeSettingsContract','TestAssistantMediaContract','TestImageDescriptionContract','TestArticleReferenceDraftContract','TestArticleReferenceListContract','TestImageGalleryStorageContract','TestArticleSummariesContract','TestWordPressPostTargetsContract','TestWordPressTermAssignmentsContract','TestWordPressEnsureTermContract','TestArticleRedirectContract','TestArticleRedirectRemovalContract','TestArticleRedirectImportCheckpointContract','TestRetainedArticleRoutesContract','TestNotFoundReportContract','TestArticleRedirectDestinationsContract','TestSchemaImportContract','TestIdentityContract','TestAccountExportContract','TestAccountErasureContract','TestUserTOTPContract','TestManagedSiteUserContract','TestEditorialWritingGuideContract','TestEditorialMCPContract','TestEditorialMCPArtworkContract','TestArticlePasswordContract','TestPasswordArticlePresentationContract','TestEditorialSEODraftContract','TestArticleSEOFocusContract','TestWordPressImportSEOFocusContract','TestSiteInstallationContract','TestReadingSettingsContract','TestPostsPageContract','TestSyndicationFeedContract','TestWordPressFeedReaderContract','TestWordPressFeedArchivePlan','TestScheduleContract','TestPendingLaunchPublicationContract','TestScheduleCoverWarningContract','TestOutboxContract','TestPreviewContract','TestSEOContract','TestImageSitemapContract','TestMailContract','TestImageJobContract','TestRestoredMailContract','TestMailTemplateContract','TestDownloadContract','TestDownloadTermsContract','TestDownloadStatisticsContract','TestPublicCacheContract','TestPublicReadQueryBudget','TestPublicSemanticSearchIndexContract','TestThemeFieldContract','TestFlexibleLayoutProjectionContract','TestSearchExcerptContract','TestThemeArticleLinksContract','TestTranslationContract','TestModuleActionContract','TestModuleProjectionContract','TestModuleStateContract','TestModulePackageIdentityContract','TestModuleRegistryGraphContract','TestPublicCollectionContract','TestTaxonomyContract','TestPublicArticleTermsContract','TestPublicCoverTextsContract','TestCoverCaptionAfterPublicationHTTPContract','TestPublicFormContract','TestFormReceiptReviewAndPromotionContract','TestFormReceiptFilterContract','TestCustomRolesContract','TestTrashContract','TestNavigationContract','TestNavigationTermContract','TestTaxonomyAliasContract','TestTaxonomyTranslationsContract','TestWordPressAttributionContract','TestPublicationDateContract','TestPublicModuleBlocksContract','TestModuleFieldBatchContract','TestDiscussionStorageContract','TestDiscussionPolicyContract','TestDiscussionSubmissionContract','TestPublicDiscussionFeedStorageContract','TestEditorialTypeFilterContract','TestEditorialReviewContract','TestEditorialCalendarContract','TestEditorialCampaignContract','TestPublicationWindowContract','TestMediaRightsContract','TestEditorialMediaExpiryContract','TestEditorialMediaImpactContract','TestSignInLimitPruneContract','TestSignInCountsOnlyFailuresContract','TestSecurityContract','TestReferenceUsageContract','TestQualityPolicyContract','TestContentQualityContract','TestContentQualityWorkContract','TestPinnedSectionsContract','TestPinnedSectionQualityContract','TestSelectiveMediaReplacementContract','TestContentPromotionContract','TestDownloadDeskContract','TestTypeFieldGroupsContract','TestEditorPreferencesContract','TestMediaReplacementVersionContract','TestMediaPickerThumbnailContract','TestAccountIdentityContract','TestAnalyticsContract','TestMeasurementSettingsContract','TestConsentStorageContract','TestNotificationContract','TestMailRecipientSearchContract','TestMailRoutesReloadContract','TestSecurityEventsContract','TestBlockPatternContract','TestDownloadEditContract','TestTaxonomyDeletionSchedulesContract','TestPageTreeContract','TestPageTreeMigrationContract','TestEditingPresenceContract','TestBuiltinModuleContract','TestBuiltinModuleMigrationContract','TestBackgroundJobsContract','TestBackgroundJobUniqueKeysUpgradeContract','TestWebhooksAndAuditFeedContract','TestAgentSiteApprovalAndDCRContract')]
    [string[]]$ServiceContract = @('TestMediaReferenceDraftContract','TestInlineImageRevisionContract','TestEditorialMediaContract','TestMediaLibraryContract','TestTypeSettingsContract','TestAssistantMediaContract','TestImageDescriptionContract','TestArticleReferenceDraftContract','TestArticleReferenceListContract','TestImageGalleryStorageContract','TestArticleSummariesContract','TestWordPressPostTargetsContract','TestWordPressTermAssignmentsContract','TestWordPressEnsureTermContract','TestArticleRedirectContract','TestArticleRedirectRemovalContract','TestArticleRedirectImportCheckpointContract','TestRetainedArticleRoutesContract','TestNotFoundReportContract','TestArticleRedirectDestinationsContract','TestSchemaImportContract','TestIdentityContract','TestAccountExportContract','TestAccountErasureContract','TestUserTOTPContract','TestManagedSiteUserContract','TestEditorialWritingGuideContract','TestEditorialMCPContract','TestEditorialMCPArtworkContract','TestArticlePasswordContract','TestPasswordArticlePresentationContract','TestEditorialSEODraftContract','TestArticleSEOFocusContract','TestWordPressImportSEOFocusContract','TestSiteInstallationContract','TestReadingSettingsContract','TestPostsPageContract','TestSyndicationFeedContract','TestWordPressFeedReaderContract','TestWordPressFeedArchivePlan','TestScheduleContract','TestPendingLaunchPublicationContract','TestScheduleCoverWarningContract','TestOutboxContract','TestPreviewContract','TestSEOContract','TestImageSitemapContract','TestMailContract','TestImageJobContract','TestRestoredMailContract','TestMailTemplateContract','TestDownloadContract','TestDownloadTermsContract','TestDownloadStatisticsContract','TestPublicCacheContract','TestPublicReadQueryBudget','TestPublicSemanticSearchIndexContract','TestThemeFieldContract','TestFlexibleLayoutProjectionContract','TestSearchExcerptContract','TestThemeArticleLinksContract','TestTranslationContract','TestModuleActionContract','TestModuleProjectionContract','TestModuleStateContract','TestModulePackageIdentityContract','TestModuleRegistryGraphContract','TestPublicCollectionContract','TestTaxonomyContract','TestPublicArticleTermsContract','TestPublicCoverTextsContract','TestCoverCaptionAfterPublicationHTTPContract','TestPublicFormContract','TestFormReceiptReviewAndPromotionContract','TestFormReceiptFilterContract','TestCustomRolesContract','TestTrashContract','TestNavigationContract','TestNavigationTermContract','TestTaxonomyAliasContract','TestTaxonomyTranslationsContract','TestWordPressAttributionContract','TestPublicationDateContract','TestPublicModuleBlocksContract','TestModuleFieldBatchContract','TestDiscussionStorageContract','TestDiscussionPolicyContract','TestDiscussionSubmissionContract','TestPublicDiscussionFeedStorageContract','TestEditorialTypeFilterContract','TestEditorialReviewContract','TestEditorialCalendarContract','TestEditorialCampaignContract','TestPublicationWindowContract','TestMediaRightsContract','TestEditorialMediaExpiryContract','TestEditorialMediaImpactContract','TestSignInLimitPruneContract','TestSignInCountsOnlyFailuresContract','TestSecurityContract','TestReferenceUsageContract','TestQualityPolicyContract','TestContentQualityContract','TestContentQualityWorkContract','TestPinnedSectionsContract','TestPinnedSectionQualityContract','TestSelectiveMediaReplacementContract','TestContentPromotionContract','TestDownloadDeskContract','TestTypeFieldGroupsContract','TestEditorPreferencesContract','TestMediaReplacementVersionContract','TestMediaPickerThumbnailContract','TestAccountIdentityContract','TestAnalyticsContract','TestMeasurementSettingsContract','TestConsentStorageContract','TestNotificationContract','TestMailRecipientSearchContract','TestMailRoutesReloadContract','TestSecurityEventsContract','TestBlockPatternContract','TestDownloadEditContract','TestTaxonomyDeletionSchedulesContract','TestPageTreeContract','TestPageTreeMigrationContract','TestEditingPresenceContract','TestBuiltinModuleContract','TestBuiltinModuleMigrationContract','TestBackgroundJobsContract','TestBackgroundJobUniqueKeysUpgradeContract','TestWebhooksAndAuditFeedContract','TestAgentSiteApprovalAndDCRContract')
)

$ErrorActionPreference = 'Stop'
if ($EnforceWriteBudgets -and ($ScaleItems -lt 1 -or $ProfileMySQLWrites)) {
    throw '-EnforceWriteBudgets requires an unprofiled scale run.'
}
if ($BackupOnly -and $ScaleItems -gt 0) { throw '-BackupOnly cannot be combined with a scale run.' }
if ($DiscussionFeedOnly -and ($BackupOnly -or $ScaleItems -gt 0)) {
    throw '-DiscussionFeedOnly cannot be combined with backup or scale runs.'
}
if ($RestoredOnly) {
    if ($BackupOnly -or $DiscussionFeedOnly -or $ScaleItems -gt 0) {
        throw '-RestoredOnly requires a dedicated functional recovery run.'
    }
    $UpgradeContract = @()
}
$previousReleaseOnly = $PSBoundParameters.ContainsKey('PreviousReleaseBinary')
$useCandidate = $PSBoundParameters.ContainsKey('CandidateReleaseBinary')
# The core schema starts from the squashed baseline (000317), and no release before it can be
# upgraded. The upgrade rehearsals return with the first release that follows the baseline.
if ($previousReleaseOnly -or $SameSchemaRelease -or $ThemeReleaseRehearsal) {
    throw 'No release before the core schema baseline 317 can be upgraded; the upgrade rehearsals return with the first release after it.'
}
if ($AccountRecoveryOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $RestoredOnly -or $previousReleaseOnly -or $ScaleItems -gt 0)) {
    throw '-AccountRecoveryOnly requires a dedicated account recovery contract run.'
}
if ($ThemeManagementOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $RestoredOnly -or $previousReleaseOnly -or $ScaleItems -gt 0)) {
    throw '-ThemeManagementOnly requires a dedicated theme management contract run.'
}
if ($NetworkOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $RestoredOnly -or $previousReleaseOnly -or $ScaleItems -gt 0)) {
    throw '-NetworkOnly requires a dedicated network contract run.'
}
if ($SearchSettingsOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-SearchSettingsOnly uses its own storage, HTTP, upgrade and native restore contracts.'
}
if ($DocumentationImportOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $SearchLanguagesOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-DocumentationImportOnly uses its own CLI, storage, upgrade and native restore contracts.'
}
if ($SearchLanguagesOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-SearchLanguagesOnly uses isolated primary, HTTP and evaluation contracts.'
}
if ($MailRoutesOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $SearchLanguagesOnly -or $PublicContentOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-MailRoutesOnly uses isolated mail storage, HTTP and native restore contracts.'
}
if ($PublicContentOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $SearchLanguagesOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-PublicContentOnly uses isolated public content storage and app HTTP contracts.'
}
if ($PublicDocumentationOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $SearchLanguagesOnly -or $PublicContentOnly -or $MailRoutesOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-PublicDocumentationOnly uses isolated public docs HTTP, storage and native restore contracts.'
}
if ($ModuleManagementOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $SearchLanguagesOnly -or $PublicContentOnly -or $MailRoutesOnly -or $PublicDocumentationOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-ModuleManagementOnly uses its own CLI/HTTP, owned storage and native restore contracts.'
}
if ($UpgradePlanOnly -and ($BackupOnly -or $DiscussionFeedOnly -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $DocumentationImportOnly -or $SearchLanguagesOnly -or $PublicContentOnly -or $MailRoutesOnly -or $PublicDocumentationOnly -or $ModuleManagementOnly -or $AdminExtensionOnly -or $RestoredOnly -or $previousReleaseOnly -or $useCandidate -or $ScaleItems -gt 0)) {
    throw '-UpgradePlanOnly uses isolated read-only storage and CLI contracts.'
}
if ($PostmarkGuardOnly -and -not $MailRoutesOnly) { throw '-PostmarkGuardOnly requires -MailRoutesOnly.' }
if ($MailgunOnly -and (-not $MailRoutesOnly -or $PostmarkGuardOnly)) { throw '-MailgunOnly requires -MailRoutesOnly without -PostmarkGuardOnly.' }
if ($SendGridOnly -and (-not $MailRoutesOnly -or $PostmarkGuardOnly -or $MailgunOnly)) { throw '-SendGridOnly requires -MailRoutesOnly without another provider-only mode.' }
if ($MailTemplatesOnly -and (-not $MailRoutesOnly -or $PostmarkGuardOnly -or $MailgunOnly -or $SendGridOnly)) { throw '-MailTemplatesOnly requires -MailRoutesOnly without a provider-only mode.' }
if ($ResponsiveImagesOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','ResponsiveImagesOnly','Verbose','Debug')) { throw '-ResponsiveImagesOnly runs only native placement and authoritative artifact restore contracts.' }
    }
}
if ($SVGMediaOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','SVGMediaOnly','Verbose','Debug')) { throw '-SVGMediaOnly runs only the SVG rendition contracts and the image contracts over the same reads.' }
    }
}
if ($VideoMediaOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','VideoMediaOnly','Verbose','Debug')) { throw '-VideoMediaOnly runs only the public video contracts and the media contracts over the same reads.' }
    }
}
if ($PublicAggregateViewsOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','PublicAggregateViewsOnly','Verbose','Debug')) { throw '-PublicAggregateViewsOnly uses isolated native public view and restore contracts.' }
    }
}
if ($PersonalKeysPart -ne 'all' -and -not $PersonalKeysOnly) { throw '-PersonalKeysPart requires -PersonalKeysOnly.' }
if ($PersonalKeysOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','PersonalKeysOnly','PersonalKeysPart','Verbose','Debug')) { throw '-PersonalKeysOnly uses isolated key lifecycle, HTTP, upgrade and restore contracts.' }
    }
}
if ($EditorialAuthorityPart -ne 'all' -and -not $EditorialAuthorityOnly) { throw '-EditorialAuthorityPart requires -EditorialAuthorityOnly.' }
if ($EditorialAuthorityOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','EditorialAuthorityOnly','EditorialAuthorityPart','Verbose','Debug')) { throw '-EditorialAuthorityOnly uses isolated session-fenced native, HTTP and restore contracts.' }
    }
}

if ($CommerceOrdersOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','CommerceOrdersOnly','Verbose','Debug')) { throw '-CommerceOrdersOnly uses isolated prepared-order upgrade and restore contracts.' }
    }
}
if ($BuiltinModulesOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','BuiltinModulesOnly','BuiltinModulesPart','Verbose','Debug')) { throw '-BuiltinModulesOnly runs the built-in module contracts in isolation.' }
    }
}
if ($CommerceQuotesOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','CommerceQuotesOnly','Verbose','Debug')) { throw '-CommerceQuotesOnly uses isolated immutable quote and opposite-dependency contracts.' }
    }
}
$fullRun = -not $BuiltinModulesOnly -and -not $RepositoryContentPackagesOnly -and -not $ContentPackageTranslationsOnly -and -not $MCPSharedDraftsOnly -and -not $PersonalKeysOnly -and -not $EditorialAuthorityOnly -and -not $CommerceOrdersOnly -and -not $MeasurementOnly -and -not $CommerceQuotesOnly -and -not $RemoteMCPOnly -and -not $PublicAggregateViewsOnly -and -not $ResponsiveImagesOnly -and -not $SVGMediaOnly -and -not $VideoMediaOnly -and -not $ThemeExamplesOnly -and -not $CrawlerReadinessOnly -and -not $UpgradePlanOnly -and -not $AdminExtensionOnly -and $ScaleItems -eq 0 -and -not $BackupOnly -and -not $DiscussionFeedOnly -and -not $AccountRecoveryOnly -and -not $ThemeManagementOnly -and -not $NetworkOnly -and -not $SearchSettingsOnly -and -not $DocumentationImportOnly -and -not $SearchLanguagesOnly -and -not $ModuleManagementOnly -and -not $PublicContentOnly -and -not $MailRoutesOnly -and -not $PublicDocumentationOnly -and -not $previousReleaseOnly
if ($useCandidate -and -not ($fullRun -or $previousReleaseOnly)) {
    throw '-CandidateReleaseBinary requires a functional run with worker restart or an upgrade rehearsal.'
}
if ($SameSchemaRelease -and -not $previousReleaseOnly) {
    throw '-SameSchemaRelease requires -PreviousReleaseBinary for the upgrade rehearsal.'
}
. (Join-Path $PSScriptRoot 'release-binary.ps1')
if ($previousReleaseOnly) {
    if ($BackupOnly -or $DiscussionFeedOnly -or $RestoredOnly -or $ScaleItems -gt 0 -or $ProfileMySQLWrites -or $EnforceWriteBudgets) {
        throw '-PreviousReleaseBinary runs as its own disposable upgrade rehearsal.'
    }
    $previousRelease = Get-ReleaseBinary $PreviousReleaseBinary
}
if ($useCandidate) {
    $candidateRelease = Get-ReleaseBinary $CandidateReleaseBinary
    if ($previousReleaseOnly -and $candidateRelease.Hash -eq $previousRelease.Hash) {
        throw 'The two executables must identify different builds.'
    }
    if ($fullRun -and $candidateRelease.Metadata -notmatch '(?m)^\s+build\s+CGO_ENABLED=0\s*$') {
        throw 'The functional run requires a Linux candidate built with CGO_ENABLED=0 for the supported database images.'
    }
}
$images = @{
    floor = @{ postgres = 'postgres:17'; mysql = 'mysql:8.4'; mariadb = 'mariadb:11.4' }
    current = @{ postgres = 'postgres:19-alpine'; mysql = 'mysql:9.7'; mariadb = 'mariadb:12.3' }
}
# The servers are services of the fixed pressprout-engines stack, the project guide's exception to
# the shared-container rule. A run starts one service at a time and removes the stack at the end.
$engineProject = 'pressprout-engines'
$engineCompose = Join-Path $PSScriptRoot 'test-engines.compose.yaml'
$engineServices = @{
    floor = @{ postgres = 'postgres17'; mysql = 'mysql84'; mariadb = 'mariadb114' }
    current = @{ postgres = 'postgres19'; mysql = 'mysql97'; mariadb = 'mariadb123' }
}
# One run at a time owns the stack. The OS releases the lock when this process ends, however it ends.
$engineLockPath = Join-Path ([IO.Path]::GetTempPath()) 'pressprout-engines.lock'
$engineLock = $null
$envKeys = @('GOOS','GOARCH','CGO_ENABLED','GOFLAGS','PRESSPROUT_ENGINES_PASSWORD','PRESSPROUT_ENGINES_DATABASE','PRESSPROUT_TEST_ENGINE',
    'PRESSPROUT_TEST_DISPOSABLE','PRESSPROUT_TEST_DATABASE','PRESSPROUT_TEST_DSN','PRESSPROUT_TEST_RESTORED',
    'PRESSPROUT_TEST_UPGRADE','PRESSPROUT_TEST_PRIVATE_FILES','PRESSPROUT_TEST_BACKUP_DSN','PRESSPROUT_TEST_BACKUP_FAILURE_DSN','PRESSPROUT_TEST_BACKUP_REPEAT_DSN',
    'PRESSPROUT_TEST_ASSISTANT_MEDIA_SCALE',
    'PRESSPROUT_TEST_RESOURCE_TOOLS_UPGRADE','PRESSPROUT_TEST_RESOURCE_TOOLS_PREDECESSOR','PRESSPROUT_TEST_DESTINATION_DSN',
    'PRESSPROUT_SCALE_TYPES','PRESSPROUT_SCALE_ITEMS','PRESSPROUT_SCALE_MYSQL_PROFILE','PRESSPROUT_SCALE_ENFORCE_WRITES')
$savedEnv = @{}
foreach ($key in $envKeys) { $savedEnv[$key] = [Environment]::GetEnvironmentVariable($key) }
$tempBase = if ($env:PRESSPROUT_TEST_ARTIFACT_DIR) { $env:PRESSPROUT_TEST_ARTIFACT_DIR } else { [IO.Path]::GetTempPath() }
$buildDir = Join-Path $tempBase ('pressprout-tests-' + [guid]::NewGuid().ToString('N'))
$storageBin = Join-Path $buildDir 'storage.test'
$appBin = Join-Path $buildDir 'app.test'
$httpBin = Join-Path $buildDir 'httpapi.test'
$importBin = Join-Path $buildDir 'importer.test'
$moduleBin = Join-Path $buildDir 'resourcetools.test'
$mailBin = Join-Path $buildDir 'mail.test'
$downloadsBin = Join-Path $buildDir 'downloads.test'
$providerAnalyticsBin = Join-Path $buildDir 'provideranalytics.test'
$workerBin = Join-Path $buildDir 'pressprout-worker'
$priorLoader = Join-Path $buildDir 'prior-ld.so'
$priorLibc = Join-Path $buildDir 'libc.so.6'
$devContainer = $null
$devBuildDir = '/tmp/pressprout-tests-' + [guid]::NewGuid().ToString('N')
$failedContracts = [Collections.Generic.List[string]]::new()

# Each independent contract owns at most two generated databases.
function New-ContractDatabase([ValidateSet('ps_', 'up_')][string]$Prefix) {
    $dbName = $Prefix + [guid]::NewGuid().ToString('N')
    $create = if ($isPostgres) {
        "createdb -U postgres $dbName"
    } else {
        "$auth && $client -uroot -e 'CREATE DATABASE $dbName'"
    }
    docker exec $containerID sh -ec $create | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "Could not create contract fixture for $imageName." }
    $managedDatabases.Created++
    return $dbName
}

function Invoke-ManagedDatabaseContract([string]$Binary, [string]$TestName, [switch]$Upgrade, [switch]$Pair, [switch]$Required,
    [ValidatePattern('^Test[A-Za-z0-9]+$')][string]$RestoredTest) {
    if ($MCPSharedDraftsOnly -and $MCPSharedDraftsContract.Count -gt 0 -and $TestName -notin $MCPSharedDraftsContract) { return }
    $owned = [Collections.Generic.List[string]]::new()
    $previousDatabase = $env:PRESSPROUT_TEST_DATABASE
    $previousDSN = $env:PRESSPROUT_TEST_DSN
    $previousDestination = $env:PRESSPROUT_TEST_DESTINATION_DSN
    $previousRestored = $env:PRESSPROUT_TEST_RESTORED
    $previousUpgrade = $env:PRESSPROUT_TEST_UPGRADE
    try {
        if ($Pair -or $RestoredTest) {
            $destination = New-ContractDatabase 'ps_'
            $owned.Add($destination)
            $env:PRESSPROUT_TEST_DESTINATION_DSN = $dsnBase + $destination + $dsnSuffix
        }
        $prefix = if ($Upgrade) { 'up_' } else { 'ps_' }
        $dbName = New-ContractDatabase $prefix
        $owned.Add($dbName)
        $env:PRESSPROUT_TEST_DATABASE = $dbName
        $env:PRESSPROUT_TEST_DSN = $dsnBase + $dbName + $dsnSuffix
        # Managed fixtures start empty even when invoked after shared restore
        # checks. Their callers resume with the original restore mode.
        $env:PRESSPROUT_TEST_RESTORED = '0'
        $env:PRESSPROUT_TEST_UPGRADE = if ($Upgrade) { '1' } else { '0' }
        $earlierFailures = $failedContracts.Count
        Invoke-IndependentContract $Binary $TestName -RequireAll:$Required
        # A contract that failed leaves no source worth restoring.
        if ($RestoredTest -and $failedContracts.Count -eq $earlierFailures) {
            $nativeRestore = if ($isPostgres) {
                "pg_dump -U postgres -Fc -f /tmp/managed-contract.dump $dbName && pg_restore --exit-on-error -U postgres -d $destination /tmp/managed-contract.dump"
            } else {
                "$auth && $dump --single-transaction -uroot $dbName > /tmp/managed-contract.sql && $client -uroot $destination < /tmp/managed-contract.sql"
            }
            docker exec $containerID sh -ec $nativeRestore
            if ($LASTEXITCODE -ne 0) { throw "Managed native restore failed for $imageName." }
            $env:PRESSPROUT_TEST_DATABASE = $destination
            $env:PRESSPROUT_TEST_DSN = $dsnBase + $destination + $dsnSuffix
            $env:PRESSPROUT_TEST_RESTORED = '1'
            Invoke-IndependentContract $Binary $RestoredTest -RequireAll
        }
    } finally {
        $env:PRESSPROUT_TEST_DATABASE = $previousDatabase
        $env:PRESSPROUT_TEST_DSN = $previousDSN
        $env:PRESSPROUT_TEST_DESTINATION_DSN = $previousDestination
        $env:PRESSPROUT_TEST_RESTORED = $previousRestored
        $env:PRESSPROUT_TEST_UPGRADE = $previousUpgrade
        $cleanupFailed = $false
        foreach ($dbName in $owned) {
            # Only names created successfully here qualify. Shared source,
            # recovery and backup databases never enter this list.
            if ($dbName -cnotmatch '^(ps_|up_)[a-f0-9]{32}$' -or $containerID -cnotmatch '^[a-f0-9]{64}$') {
                throw 'Refusing to remove a database outside the disposable fixture.'
            }
            $drop = if ($isPostgres) { "dropdb -U postgres $dbName" }
                else { "$auth && $client -uroot -e 'DROP DATABASE $dbName'" }
            docker exec $containerID sh -ec $drop
            if ($LASTEXITCODE -eq 0) { $managedDatabases.Removed++ }
            else { $cleanupFailed = $true }
        }
        if ($cleanupFailed) { throw "Could not remove an independent fixture for $imageName." }
    }
}

# On the owner's PC Go runs only in the devhelper stack's dev container (AIGuides local-dev.md,
# "Containers"): it builds into its own /tmp and the binary is copied into this run's build
# directory. CI runners have no such stack and build with their own Go.
function Build-TestBinary([string]$Package, [string]$Output, [string]$Failure, [switch]$Executable) {
    $target = if ($devContainer) { $devBuildDir + '/' + (Split-Path -Leaf $Output) } else { $Output }
    $goArgs = if ($Executable) { @('build', '-o', $target, $Package) } else { @('test', '-c', '-o', $target, $Package) }
    if (-not $devContainer) {
        go @goArgs | Out-Host
        if ($LASTEXITCODE -ne 0) { throw $Failure }
        return
    }
    docker compose -p devhelper exec -T -u dev -w $devRepository -e GOOS=linux -e "GOARCH=$env:GOARCH" -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false dev go @goArgs | Out-Host
    if ($LASTEXITCODE -ne 0) { throw $Failure }
    docker cp "${devContainer}:$target" $Output | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "Could not copy the $Package build out of the dev container." }
}

# A database contract that no list names would never run. Go finds them; see TestDatabaseContractInventory.
function Assert-ContractInventory {
    $goArgs = @('test', '-count=1', '-run', 'ContractInventory$', './internal/storage')
    if ($devContainer) {
        docker compose -p devhelper exec -T -u dev -w $devRepository -e GOFLAGS=-buildvcs=false dev go @goArgs | Out-Host
    } else {
        go @goArgs | Out-Host
    }
    if ($LASTEXITCODE -ne 0) { throw 'A database contract is in no list, or a list names one that does not exist.' }
}

# The dev service binds the Windows projects folder (a WSL path such as /mnt/d/Development/projects/apps)
# at /work/win, so the repository has a path there.
function Get-DevRepository {
    $repository = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
    $mount = docker inspect --format '{{range .Mounts}}{{if eq .Destination "/work/win"}}{{.Source}}{{end}}{{end}}' $devContainer
    if ($LASTEXITCODE -ne 0 -or $mount -notmatch '^/mnt/([a-z])/(.+)$') { throw 'The dev container does not bind the Windows projects folder at /work/win.' }
    $projects = $Matches[1].ToUpperInvariant() + ':\' + $Matches[2].Replace('/', '\').TrimEnd('\') + '\'
    if (-not $repository.StartsWith($projects, [StringComparison]::OrdinalIgnoreCase)) {
        throw "The dev container builds only repositories under $projects."
    }
    return '/work/win/' + $repository.Substring($projects.Length).Replace('\', '/')
}

# Another live run keeps the lock: refuse rather than take its servers away. With the lock held, no
# other run is alive, so whatever a killed run left behind goes: the stack and its build output.
function Lock-EngineStack {
    try {
        $script:engineLock = [IO.File]::Open($engineLockPath, [IO.FileMode]::OpenOrCreate, [IO.FileAccess]::ReadWrite, [IO.FileShare]::None)
    } catch {
        throw "Another test-storage.ps1 run is using the $engineProject stack ($($_.Exception.InnerException.Message))."
    }
    # The servers use tmpfs. Removing their containers resets the fixtures
    # without deleting Docker volumes or images.
    docker compose -p $engineProject -f $engineCompose down --remove-orphans | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "Could not remove the earlier $engineProject stack." }
    if ($devContainer) {
        docker compose -p devhelper exec -T -u dev dev sh -c 'rm -rf /tmp/pressprout-tests-*'
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove earlier build output from the dev container.' }
    }
    Get-ChildItem -LiteralPath $tempBase -Directory -Filter 'pressprout-tests-*' |
        Where-Object { $_.Name -match '^pressprout-tests-[0-9a-f]{32}$' -and $_.FullName -ne $buildDir } |
        Remove-Item -Recurse -Force
}

# The Alpine database image has musl. Stage a loader/libc pair from the Debian dev container for
# older dynamically linked Go executables.
function Copy-PreviousReleaseRuntime {
    if (-not $devContainer) { throw 'Staging an older release runtime needs the devhelper dev container.' }
    $loaderPath = if ($env:GOARCH -eq 'amd64') { '/usr/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2' } else { '/usr/lib/aarch64-linux-gnu/ld-linux-aarch64.so.1' }
    $libcPath = if ($env:GOARCH -eq 'amd64') { '/usr/lib/x86_64-linux-gnu/libc.so.6' } else { '/usr/lib/aarch64-linux-gnu/libc.so.6' }
    docker cp -L "${devContainer}:$loaderPath" $priorLoader
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the loader from the dev container.' }
    docker cp -L "${devContainer}:$libcPath" $priorLibc
    if ($LASTEXITCODE -ne 0) { throw 'Could not read libc from the dev container.' }
    docker exec $containerID mkdir -p /tmp/prior-runtime
    if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the isolated runtime directory.' }
    docker cp $priorLoader "${containerID}:/tmp/prior-runtime/ld.so"
    if ($LASTEXITCODE -ne 0) { throw 'Could not stage the loader in the Alpine fixture.' }
    docker cp $priorLibc "${containerID}:/tmp/prior-runtime/libc.so.6"
    if ($LASTEXITCODE -ne 0) { throw 'Could not stage libc in the Alpine fixture.' }
    docker exec $containerID chmod 755 /tmp/prior-runtime/ld.so
    if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the loader in the Alpine fixture.' }
}

function Invoke-ContractBinary([string]$Binary, [string]$TestName, [switch]$RequireAll) {
    $envArgs = @()
    foreach ($key in $envKeys) {
        if ($key.StartsWith('PRESSPROUT_') -and [Environment]::GetEnvironmentVariable($key)) {
            $envArgs += @('-e',$key)
        }
    }
    $testArgs = @("/tmp/$Binary", "-test.run=^${TestName}$", '-test.v', '-test.timeout=45m')
    if ($Binary -eq 'app.test') { $envArgs += @('-e','PRESSPROUT_TEST_TYPE_FILE=/tmp/resource-type.json') }
    if ($TestName -eq 'TestBilingualPublicationWorkerRestart') {
        $envArgs += @('-e','PRESSPROUT_TEST_WORKER_CLI=/tmp/pressprout-worker')
        if ($useCandidate) { $envArgs += @('-e',"PRESSPROUT_TEST_WORKER_CLI_SHA256=$($candidateRelease.Hash)") }
    }
    if ($TestName -eq 'TestThemeExamplesPublicationContract') {
        $envArgs += @('-e','PRESSPROUT_TEST_THEME_EXAMPLES=/tmp/pressprout-theme-examples')
    }
    if ($TestName -eq 'TestPublicSite') {
        $envArgs += @(
            '-e','PRESSPROUT_TEST_ARCHIVE_THEMES=/tmp/pressprout-archive-themes',
            '-e','PRESSPROUT_TEST_NAVIGATION_THEME=/tmp/pressprout-navigation-theme',
            '-e','PRESSPROUT_TEST_WORDPRESS_FIXTURES=/tmp/wordpress'
        )
    }
    if ($Binary -eq 'importer.test') { $envArgs += @('-e','PRESSPROUT_TEST_ACF_FIXTURES=/tmp/wordpress') }
    $output = @(docker exec @envArgs $containerID @testArgs)
    $exitCode = $LASTEXITCODE
    $output | ForEach-Object { Write-Host $_ }
    if ($exitCode -ne 0 -or -not ($output -match "^--- PASS: ${TestName} \(") -or
        (($RequireAll -or $AccountRecoveryOnly -or $ThemeManagementOnly -or $NetworkOnly) -and ($output -match '^\s*--- SKIP:'))) {
        throw "$TestName did not pass for $imageName."
    }
}

# Each caller provisions an independent database or runs in the restored one after it is
# verified. Record an isolated failure so the remaining fixtures still run, then fail the
# overall suite at the end.
function Invoke-IndependentContract([string]$Binary, [string]$TestName, [switch]$RequireAll) {
    try {
        Invoke-ContractBinary $Binary $TestName -RequireAll:$RequireAll
    } catch {
        $failedContracts.Add("$TestName ($imageName)")
        Write-Warning $_.Exception.Message
    }
}

function Invoke-BackupCLIContract([string]$TestName = 'TestBackupCLIContract') {
    $databases = @('pressprout_bundle_source','pressprout_bundle_restore','pressprout_bundle_repeat')
    if ($TestName -eq 'TestBackupCLIContract') { $databases += 'pressprout_bundle_failure' }
    foreach ($backupDB in $databases) {
        $createBackup = if ($isPostgres) {
            "dropdb -U postgres --if-exists $backupDB && createdb -U postgres $backupDB"
        } else {
            "$auth && $client -h 127.0.0.1 -uroot -e 'DROP DATABASE IF EXISTS $backupDB; CREATE DATABASE $backupDB'"
        }
        docker exec $containerID sh -ec $createBackup
        if ($LASTEXITCODE -ne 0) { throw "Could not create backup fixture for $imageName." }
    }
    $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_bundle_source' + $dsnSuffix
    $env:PRESSPROUT_TEST_BACKUP_DSN = $dsnBase + 'pressprout_bundle_restore' + $dsnSuffix
    if ($TestName -eq 'TestBackupCLIContract') {
        $env:PRESSPROUT_TEST_BACKUP_FAILURE_DSN = $dsnBase + 'pressprout_bundle_failure' + $dsnSuffix
    }
    $env:PRESSPROUT_TEST_BACKUP_REPEAT_DSN = $dsnBase + 'pressprout_bundle_repeat' + $dsnSuffix
    Invoke-ContractBinary app.test $TestName
}

if ($MeasurementPart -ne 'all' -and -not $MeasurementOnly) { throw '-MeasurementPart requires -MeasurementOnly.' }
if ($MeasurementOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','MeasurementOnly','MeasurementPart','Verbose','Debug')) { throw '-MeasurementOnly runs only its managed storage and HTTP contracts.' }
    }
}

if ($ThemeExamplesOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','ThemeExamplesOnly','Verbose','Debug')) { throw '-ThemeExamplesOnly runs only the native example publication contract.' }
    }
}

if ($CrawlerReadinessOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','CrawlerReadinessOnly','Verbose','Debug')) { throw '-CrawlerReadinessOnly runs only the managed readiness HTTP and runtime-wiring contracts.' }
    }
}

if ($RepositoryContentPackagesPart -ne 'all' -and -not $RepositoryContentPackagesOnly) { throw '-RepositoryContentPackagesPart requires -RepositoryContentPackagesOnly.' }
if ($RepositoryContentPackagesOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','RepositoryContentPackagesOnly','RepositoryContentPackagesPart','Verbose','Debug')) { throw '-RepositoryContentPackagesOnly uses managed native repository imports and restore fixtures.' }
    }
}
if ($ContentPackageTranslationsPart -ne 'all' -and -not $ContentPackageTranslationsOnly) { throw '-ContentPackageTranslationsPart requires -ContentPackageTranslationsOnly.' }
if ($ContentPackageTranslationsOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','ContentPackageTranslationsOnly','ContentPackageTranslationsPart','Verbose','Debug')) { throw '-ContentPackageTranslationsOnly uses managed native import, translation and restore contracts.' }
    }
}
if ($MCPSharedDraftsPart -ne 'all' -and -not $MCPSharedDraftsOnly) { throw '-MCPSharedDraftsPart requires -MCPSharedDraftsOnly.' }
if ($MCPSharedDraftsContract.Count -gt 0 -and -not $MCPSharedDraftsOnly) { throw '-MCPSharedDraftsContract requires -MCPSharedDraftsOnly.' }
if ($MCPSharedDraftsOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','MCPSharedDraftsOnly','MCPSharedDraftsPart','MCPSharedDraftsContract','Verbose','Debug')) { throw '-MCPSharedDraftsOnly uses isolated native OAuth editorial and legacy compatibility contracts.' }
    }
}
if ($RemoteMCPOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','RemoteMCPOnly','Verbose','Debug')) { throw '-RemoteMCPOnly runs only its isolated managed contracts.' }
    }
}
if ($AdminExtensionOnly) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Engine','Line','AdminExtensionOnly','Verbose','Debug')) { throw '-AdminExtensionOnly runs only its managed operator-context and CLI/HTTP contracts.' }
    }
}

try {
    [void][IO.Directory]::CreateDirectory($buildDir)
    $env:GOARCH = docker version --format '{{.Server.Arch}}'
    if ($LASTEXITCODE -ne 0 -or $env:GOARCH -notin @('amd64','arm64')) { throw 'A local amd64 or arm64 Linux Docker server is required.' }
    if ($previousReleaseOnly -and $previousRelease.Metadata -notmatch "(?m)^\s+build\s+GOARCH=$env:GOARCH\s*$") {
        throw 'The supplied Linux binary architecture must match the local Docker server.'
    }
    if ($env:CI -eq 'true') {
        $env:GOOS = 'linux'
        $env:CGO_ENABLED = '0'
        $env:GOFLAGS = '-buildvcs=false'
    } else {
        $devContainer = docker compose -p devhelper ps -q dev
        if ($LASTEXITCODE -ne 0 -or $devContainer -notmatch '^[a-f0-9]{64}$') { throw 'Start the devhelper stack: test binaries are built in its dev container.' }
        $devRepository = Get-DevRepository
    }
    Assert-ContractInventory
    Lock-EngineStack
    if ($devContainer) {
        docker compose -p devhelper exec -T -u dev dev mkdir -p $devBuildDir
        if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the build directory in the dev container.' }
    }
    if (-not $ThemeExamplesOnly -and -not $CrawlerReadinessOnly -and -not $BackupOnly -and -not $previousReleaseOnly) {
        Build-TestBinary ./internal/storage $storageBin 'Storage test build failed.'
    }
    if (-not ($RepositoryContentPackagesOnly -and $RepositoryContentPackagesPart -notin @('all','adapters','remaining')) -and -not ($ContentPackageTranslationsOnly -and $ContentPackageTranslationsPart -in @('storage','retirement')) -and -not ($MCPSharedDraftsOnly -and $MCPSharedDraftsPart -in @('storage','remaining'))) {
    Build-TestBinary ./internal/app $appBin 'CLI test build failed.'
    }
    if (($MCPSharedDraftsOnly -and $MCPSharedDraftsPart -in @('all','app')) -or $PersonalKeysOnly -or $EditorialAuthorityOnly -or $MeasurementOnly -or $CrawlerReadinessOnly -or $fullRun -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $SearchLanguagesOnly -or $MailRoutesOnly -or $SVGMediaOnly -or $VideoMediaOnly -or $BuiltinModulesOnly) {
        Build-TestBinary ./internal/httpapi $httpBin 'Editorial HTTP test build failed.'
    }
    if ($fullRun) {
        Build-TestBinary ./internal/importer $importBin 'Importer test build failed.'
        Build-TestBinary ./internal/modules/resourcetools $moduleBin 'Resource Tools test build failed.'
        Build-TestBinary ./internal/downloads $downloadsBin 'Downloads test build failed.'
        Build-TestBinary ./internal/provideranalytics $providerAnalyticsBin 'Provider analytics test build failed.'
    }
    if ($fullRun -or $MailRoutesOnly) {
        Build-TestBinary ./internal/mail $mailBin 'Mail worker test build failed.'
    }
    if ($useCandidate) {
        if ($candidateRelease.Metadata -notmatch "(?m)^\s+build\s+GOARCH=$env:GOARCH\s*$") { throw 'The candidate binary does not match the Docker server architecture.' }
        # Only the private staging copy belongs to the harness cleanup.
        Copy-Item -LiteralPath $candidateRelease.Path -Destination $workerBin
    } elseif ($fullRun -or $previousReleaseOnly) {
        Build-TestBinary ./cmd/pressprout $workerBin 'Current Pressprout CLI build failed.' -Executable
    }

    foreach ($databaseEngine in $Engine) {
        $imageName = $images[$Line][$databaseEngine]
        $service = $engineServices[$Line][$databaseEngine]
        $glibcBuild = '(?m)^\s+build\s+CGO_ENABLED=1\s*$'
        $stagePriorRuntime = $previousReleaseOnly -and $imageName.EndsWith('-alpine') -and
            ($previousRelease.Metadata -match $glibcBuild -or ($useCandidate -and $candidateRelease.Metadata -match $glibcBuild))
        $containerID = $null
        $managedDatabases = @{Created = 0; Removed = 0}
        $credential = [guid]::NewGuid().ToString('N')
        $fixtureDB = 'ps_' + [guid]::NewGuid().ToString('N')
        $env:PRESSPROUT_TEST_ENGINE = $databaseEngine
        $env:PRESSPROUT_TEST_DISPOSABLE = '1'
        $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
        $env:PRESSPROUT_TEST_RESTORED = '0'
        $env:PRESSPROUT_TEST_UPGRADE = '0'
        $isPostgres = $databaseEngine -eq 'postgres'
        $env:PRESSPROUT_ENGINES_PASSWORD = $credential
        $env:PRESSPROUT_ENGINES_DATABASE = $fixtureDB
        if ($isPostgres) {
            $probe = "pg_isready -q -h 127.0.0.1 -U postgres -d $fixtureDB"
            $dsnBase = "postgres://postgres:${credential}@127.0.0.1:5432/"
            $dsnSuffix = '?sslmode=disable'
            $createRestored = 'createdb -U postgres pressprout_restore'
            $restore = "pg_dump -U postgres -Fc -f /tmp/pressprout.dump $fixtureDB && createdb -U postgres pressprout_restore && pg_restore --exit-on-error -U postgres -d pressprout_restore /tmp/pressprout.dump"
        } else {
            $dsnBase = "root:${credential}@tcp(127.0.0.1:3306)/"
            $dsnSuffix = ''
            $client = 'mysql'
            $dump = 'mysqldump --no-tablespaces --set-gtid-purged=OFF'
            if ($databaseEngine -eq 'mariadb') {
                # These client commands run inside the disposable isolated
                # container only. Suppress its transient self-signed TLS.
                $client = 'mariadb --disable-ssl'
                $dump = 'mariadb-dump --disable-ssl'
            }
            $auth = 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"'
            $probe = "$auth && $client -h 127.0.0.1 -uroot -N -e 'SELECT 1' $fixtureDB"
            $createRestored = "$auth && $client -uroot -e 'CREATE DATABASE pressprout_restore'"
            $restore = "$createRestored && $dump --single-transaction -uroot $fixtureDB > /tmp/pressprout.sql && $client -uroot pressprout_restore < /tmp/pressprout.sql"
        }
        try {
            Write-Host "Starting $imageName as $engineProject/$service"
            docker compose -p $engineProject -f $engineCompose up -d --no-deps $service | Out-Host
            if ($LASTEXITCODE -ne 0) { throw "Could not start $imageName." }
            $containerID = docker compose -p $engineProject -f $engineCompose ps -q $service
            if ($LASTEXITCODE -ne 0 -or $containerID -notmatch '^[a-f0-9]{64}$') { throw "Could not find the $service container." }
            if (-not $ThemeExamplesOnly -and -not $CrawlerReadinessOnly -and -not $BackupOnly -and -not $previousReleaseOnly) {
                docker cp $storageBin "${containerID}:/tmp/storage.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy storage test binary.' }
                docker exec $containerID chmod 755 /tmp/storage.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare test binaries.' }
            }
            if (-not ($RepositoryContentPackagesOnly -and $RepositoryContentPackagesPart -notin @('all','adapters','remaining')) -and -not ($ContentPackageTranslationsOnly -and $ContentPackageTranslationsPart -in @('storage','retirement')) -and -not ($MCPSharedDraftsOnly -and $MCPSharedDraftsPart -in @('storage','remaining'))) {
            docker cp $appBin "${containerID}:/tmp/app.test"
            if ($LASTEXITCODE -ne 0) { throw 'Could not copy CLI test binary.' }
            docker exec $containerID chmod 755 /tmp/app.test
            if ($LASTEXITCODE -ne 0) { throw 'Could not prepare CLI test binary.' }
            }
            if ($previousReleaseOnly) {
                docker cp $previousRelease.Path "${containerID}:/tmp/pressprout-prior"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy the supplied prior CLI.' }
                docker cp $workerBin "${containerID}:/tmp/pressprout-worker"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy the current CLI.' }
                docker exec $containerID chmod 755 /tmp/pressprout-prior /tmp/pressprout-worker
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the rehearsal binaries.' }
                if ($stagePriorRuntime) { Copy-PreviousReleaseRuntime }
            }
            if (($MCPSharedDraftsOnly -and $MCPSharedDraftsPart -in @('all','app')) -or $PersonalKeysOnly -or $EditorialAuthorityOnly -or $MeasurementOnly -or $CrawlerReadinessOnly -or $fullRun -or $ThemeManagementOnly -or $NetworkOnly -or $SearchSettingsOnly -or $SearchLanguagesOnly -or $MailRoutesOnly -or $SVGMediaOnly -or $VideoMediaOnly -or $BuiltinModulesOnly) {
                docker cp $httpBin "${containerID}:/tmp/httpapi.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy HTTP test binary.' }
                docker exec $containerID chmod 755 /tmp/httpapi.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare HTTP test binary.' }
            }
            if ($ThemeExamplesOnly -or $fullRun) {
                docker exec $containerID mkdir -p /tmp/pressprout-theme-examples
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the theme package fixture.' }
                foreach ($example in @('reading-room-react','field-atlas-vue','exhibit-bootstrap','bench-notes-svelte','signal-desk-htmx')) {
                    docker cp "examples/themes/$example/theme" ("{0}:/tmp/pressprout-theme-examples/{1}" -f $containerID,$example)
                    if ($LASTEXITCODE -ne 0) { throw "Could not copy prepared theme $example." }
                }
            }
            if ($fullRun) {
                docker cp $downloadsBin "${containerID}:/tmp/downloads.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy downloads test binary.' }
                docker exec $containerID chmod 755 /tmp/downloads.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare downloads test binary.' }
                docker cp $providerAnalyticsBin "${containerID}:/tmp/provideranalytics.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy provideranalytics test binary.' }
                docker exec $containerID chmod 755 /tmp/provideranalytics.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare provideranalytics test binary.' }
                docker cp $workerBin "${containerID}:/tmp/pressprout-worker"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy worker CLI.' }
                docker exec $containerID chmod 755 /tmp/pressprout-worker
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare worker CLI.' }
                docker cp testdata/resource-type.json "${containerID}:/tmp/resource-type.json"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy type definition fixture.' }
                docker cp $importBin "${containerID}:/tmp/importer.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy importer test binary.' }
                docker cp testdata/wordpress "${containerID}:/tmp/wordpress"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy synthetic import fixtures.' }
                docker cp themes "${containerID}:/tmp/pressprout-archive-themes"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy the example theme releases.' }
                docker cp testdata/theme-navigation "${containerID}:/tmp/pressprout-navigation-theme"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy the navigation theme fixture.' }
                # The documentation package contract reads the examples relative to its package.
                docker exec $containerID mkdir -p /examples
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the example schemas.' }
                docker cp examples/content-types "${containerID}:/examples/content-types"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy the example schemas.' }
                docker exec $containerID chmod 755 /tmp/importer.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare service test binaries.' }
                docker cp $moduleBin "${containerID}:/tmp/resourcetools.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy Resource Tools test binary.' }
                docker exec $containerID chmod 755 /tmp/resourcetools.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare Resource Tools test binary.' }
            }
            if ($fullRun -or $MailRoutesOnly) {
                docker cp $mailBin "${containerID}:/tmp/mail.test"
                if ($LASTEXITCODE -ne 0) { throw 'Could not copy mail worker test binary.' }
                docker exec $containerID chmod 755 /tmp/mail.test
                if ($LASTEXITCODE -ne 0) { throw 'Could not prepare mail worker test binary.' }
            }
            $deadline = [datetime]::UtcNow.AddMinutes(3)
            do {
                docker exec $containerID sh -ec $probe *> $null
                if ($LASTEXITCODE -eq 0) { break }
                # A server that exited cannot become ready on a later poll.
                # Report its exit separately from a slow database startup.
                $running = docker inspect --format '{{.State.Running}}' $containerID 2>$null
                if ($LASTEXITCODE -eq 0 -and $running -eq 'false') {
                    throw "$imageName exited before the database became ready."
                }
                if ($LASTEXITCODE -ne 0) {
                    throw "Docker could no longer inspect $imageName during startup."
                }
                if ([datetime]::UtcNow -ge $deadline) { throw "Database readiness timed out for $imageName." }
                Start-Sleep -Milliseconds 500
            } while ($true)
            if ($BackupOnly) {
                Invoke-BackupCLIContract
                Invoke-BackupCLIContract TestBackupDuringEditsContract
                continue
            }
            if ($DiscussionFeedOnly) {
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                Invoke-ContractBinary storage.test TestPublicDiscussionFeedStorageContract
                Invoke-ManagedDatabaseContract app.test TestSiteDiscussionFeedContract -Required
                continue
            }
            if ($AccountRecoveryOnly) {
                $version = if ($isPostgres) { "psql -U postgres -Atc 'SHOW server_version'" }
                    else { "$auth && $client -uroot -N -e 'SELECT VERSION()'" }
                docker exec $containerID sh -ec $version
                if ($LASTEXITCODE -ne 0) { throw "Could not identify the server version for $imageName." }
                Invoke-ManagedDatabaseContract storage.test TestUserTOTPContract -Required
                Invoke-ManagedDatabaseContract storage.test TestUserRecoveryCodesContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestRecoveryCodesHTTPContract -Required
                Invoke-ManagedDatabaseContract storage.test TestPasswordRecoveryContract
                Invoke-ManagedDatabaseContract storage.test TestAccountInvitationContract
                Invoke-ManagedDatabaseContract app.test TestAccountInvitationHTTPAndSMTPContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestDeskUsersHTTPContract -Required
                Invoke-ManagedDatabaseContract storage.test TestPasswordRecoveryRestoreContract
                Invoke-ManagedDatabaseContract app.test TestPasswordRecoveryHTTPAndSMTPContract
                continue
            }
            if ($ThemeManagementOnly) {
                $version = if ($isPostgres) { "psql -U postgres -Atc 'SHOW server_version'" }
                    else { "$auth && $client -uroot -N -e 'SELECT VERSION()'" }
                docker exec $containerID sh -ec $version
                if ($LASTEXITCODE -ne 0) { throw "Could not identify the server version for $imageName." }
                Invoke-ManagedDatabaseContract storage.test TestManagedThemeActivationContract
                Invoke-ManagedDatabaseContract httpapi.test TestThemeManagementHTTPContract
                Invoke-ManagedDatabaseContract app.test TestPreparedThemeDevelopmentContract -Required
                continue
            }
            if ($NetworkOnly) {
                Invoke-ManagedDatabaseContract storage.test TestNetworkDirectoryContract -Required
                Invoke-ManagedDatabaseContract storage.test TestNetworkProvisionContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestNetworkDirectoryHTTPContract -Required
                Invoke-ManagedDatabaseContract storage.test TestFederatedIdentityContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestFederatedSignInHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestNetworkProvisionCLIContract -Pair -Required
                continue
            }
            if ($UpgradePlanOnly) {
                $env:PRESSPROUT_TEST_UPGRADE = '1'
                Invoke-ManagedDatabaseContract storage.test TestStorageUpgradePlan -Upgrade -Required
                $env:PRESSPROUT_TEST_UPGRADE = '0'
                Invoke-ManagedDatabaseContract app.test TestUpgradePlanCLIContract -Required
                continue
            }
            if ($MailRoutesOnly) {
                if ($MailTemplatesOnly) {
                    Invoke-ManagedDatabaseContract storage.test TestAccountErasureContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMailTemplateContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestMailTemplatesHTTPContract -Required
                    continue
                }
                if ($SendGridOnly) {
                    Invoke-ManagedDatabaseContract mail.test TestSendGridWorkerContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptRestoreSource -RestoredTest TestSendGridReceiptRestored -Required
                    continue
                }
                if ($MailgunOnly) {
                    Invoke-ManagedDatabaseContract mail.test TestMailgunWorkerContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptRestoreSource -RestoredTest TestMailgunReceiptRestored -Required
                    continue
                }
                if ($PostmarkGuardOnly) {
                    continue
                }
                Invoke-ManagedDatabaseContract httpapi.test TestPostmarkWebhookStorageContract -Required
                Invoke-ManagedDatabaseContract storage.test TestPostmarkEventContract -Required
                Invoke-ManagedDatabaseContract storage.test TestPostmarkEventFactsAndExpiry -Required
                Invoke-ManagedDatabaseContract storage.test TestPostmarkEventRestoreSource -RestoredTest TestPostmarkEventRestored -Required
                Invoke-ManagedDatabaseContract mail.test TestMailgunWorkerContract -Required
                Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptContract -Required
                Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptRestoreSource -RestoredTest TestMailgunReceiptRestored -Required
                Invoke-ManagedDatabaseContract mail.test TestSendGridWorkerContract -Required
                Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptContract -Required
                Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptRestoreSource -RestoredTest TestSendGridReceiptRestored -Required
                Invoke-ManagedDatabaseContract storage.test TestMailReceiptContract -Required
                Invoke-ManagedDatabaseContract storage.test TestMailReceiptFailures -Required
                Invoke-ManagedDatabaseContract storage.test TestMailReceiptRestoreSource -RestoredTest TestMailReceiptRestored -Required
                Invoke-ManagedDatabaseContract httpapi.test TestNotifySecurityHTTPContract -Required
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                Invoke-ContractBinary storage.test TestMailRoutesReloadContract -RequireAll
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Mail routes native dump or restore failed for $imageName." }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
                $env:PRESSPROUT_TEST_RESTORED = '1'
                Invoke-ContractBinary storage.test TestMailRoutesReloadRestored -RequireAll
                $env:PRESSPROUT_TEST_RESTORED = $null
                continue
            }
            if ($ResponsiveImagesOnly) {
                Invoke-ManagedDatabaseContract app.test TestResponsiveImagesHTTPContract -Required
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                $env:PRESSPROUT_TEST_PRIVATE_FILES = '/tmp/pressprout-private-source'
                Invoke-ContractBinary app.test TestResponsiveImagesRestoreSource -RequireAll
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Responsive images native dump or restore failed for $imageName." }
                docker exec $containerID cp -a /tmp/pressprout-private-source /tmp/pressprout-private-restored
                if ($LASTEXITCODE -ne 0) { throw 'Could not restore the authoritative image blobs fixture.' }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
                $env:PRESSPROUT_TEST_RESTORED = '1'
                $env:PRESSPROUT_TEST_PRIVATE_FILES = '/tmp/pressprout-private-restored'
                Invoke-ContractBinary app.test TestVerifyPrivateRestored -RequireAll
                $env:PRESSPROUT_TEST_RESTORED = $null
                continue
            }
            if ($SVGMediaOnly) {
                Invoke-ManagedDatabaseContract storage.test TestSVGRenditionContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestSVGMediaHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestSVGImagePublicationContract -Required
                # Contracts over the rendition reads that now carry the format.
                foreach ($serviceTest in @('TestMediaPickerThumbnailContract','TestPreviewContract','TestImageGalleryStorageContract','TestInlineImageRevisionContract','TestPublicCoverTextsContract','TestImageSitemapContract','TestPasswordArticlePresentationContract','TestEditorialMCPContract','TestAssistantMediaContract','TestImageDescriptionContract','TestPublicCacheContract','TestSEOContract','TestPublicCollectionContract')) {
                    Invoke-ManagedDatabaseContract storage.test $serviceTest -Required
                }
                Invoke-ManagedDatabaseContract storage.test TestAgentMigrationsContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestPrivateMediaPreviewHTTPContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestSiteSEOHTTPContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestAIMediaHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestImageSitemapPublicationContract -Required
                Invoke-ManagedDatabaseContract app.test TestPublicSiteSEOContract -Required
                Invoke-ManagedDatabaseContract app.test TestArticlePasswordPublicContract -Required
                Invoke-ManagedDatabaseContract app.test TestResponsiveImagesHTTPContract -Required
                continue
            }
            if ($VideoMediaOnly) {
                Invoke-ManagedDatabaseContract storage.test TestPublicVideoContract -RestoredTest TestPublicVideoRestored -Required
                Invoke-ManagedDatabaseContract app.test TestVideoPublicationContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestVideoMCPContract -Required
                # Contracts over the media library, field and draft reads that now carry videos.
                foreach ($serviceTest in @('TestMediaLibraryContract','TestEditorialMediaContract','TestMediaReferenceDraftContract','TestMediaReplacementVersionContract','TestEditorialMediaImpactContract','TestSelectiveMediaReplacementContract','TestThemeFieldContract','TestFlexibleLayoutProjectionContract','TestImageGalleryStorageContract','TestReferenceUsageContract','TestContentPromotionContract','TestPublicCacheContract','TestPublicReadQueryBudget','TestPreviewContract','TestSVGRenditionContract','TestAgentMigrationsContract')) {
                    Invoke-ManagedDatabaseContract storage.test $serviceTest -Required
                }
                Invoke-ManagedDatabaseContract httpapi.test TestPrivateMediaPreviewHTTPContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestSVGMediaHTTPContract -Required
                continue
            }
            if ($PublicAggregateViewsOnly) {
                Invoke-ManagedDatabaseContract storage.test TestPublicAggregateSnapshotContract -Required
                Invoke-ManagedDatabaseContract app.test TestPublicAggregateViewsHTTPContract -RestoredTest TestPublicAggregateViewsRestored -Required
                Invoke-ManagedDatabaseContract app.test TestCatalogPublicViewsHTTPContract -Required
                continue
            }
            if ($PublicDocumentationOnly) {
                Invoke-ManagedDatabaseContract storage.test TestPublicDocumentationContract -RestoredTest TestPublicDocumentationRestored -Required
                Invoke-ManagedDatabaseContract app.test TestPublicDocumentationAPIContract -Required
                continue
            }
            if ($ThemeExamplesOnly) {
                Invoke-ManagedDatabaseContract app.test TestThemeExamplesPublicationContract -Required
                continue
            }
            if ($CrawlerReadinessOnly) {
                Invoke-ManagedDatabaseContract httpapi.test TestCrawlerReadinessHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestCrawlerReadinessSiteContract -Required
                continue
            }
            if ($PublicContentOnly) {
                Invoke-ManagedDatabaseContract storage.test TestPublicContentContract -Required
                Invoke-ManagedDatabaseContract storage.test TestPublicSitePresentationContract -Required
                Invoke-ManagedDatabaseContract app.test TestPublicContentAPIContract -Required
                continue
            }
            if ($SearchLanguagesOnly) {
                Invoke-ManagedDatabaseContract storage.test TestSearchLanguagesContract -Required
                Invoke-ManagedDatabaseContract httpapi.test TestSearchLanguagesHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestSearchLanguagesEvaluationContract -Required
                continue
            }
            if ($RepositoryContentPackagesOnly) {
                if ($RepositoryContentPackagesPart -in @('all','storage')) {
                    Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackageContract -RestoredTest TestRepositoryContentPackageRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationContract -RestoredTest TestContentPromotionTranslationRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestSyndicationFeedContract -Required
                }
                if ($RepositoryContentPackagesPart -in @('all','large','remaining')) { Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackageLargeBaselineContract -RestoredTest TestRepositoryContentPackageLargeBaselineRestored -Required }
                if ($RepositoryContentPackagesPart -in @('all','races','remaining')) { Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackagePurgeRaceContract -Required }
                if ($RepositoryContentPackagesPart -in @('all','adapters','remaining')) { Invoke-ManagedDatabaseContract app.test TestRepositoryContentPackageCLIContract -Required }
                continue
            }
            if ($ContentPackageTranslationsOnly) {
                Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationRetirementContract -Required
                if ($ContentPackageTranslationsPart -in @('all','storage')) {
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationContract -RestoredTest TestContentPromotionTranslationRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationBudgetContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationReferencesContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestTranslationContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionContract -Required
                }
                if ($ContentPackageTranslationsPart -in @('all','adapters')) {
                    Invoke-ManagedDatabaseContract app.test TestContentPackageTranslationCLIContract -Required
                }
                continue
            }
            if ($MCPSharedDraftsOnly) {
                if ($MCPSharedDraftsPart -ne 'app') {
                    Invoke-ManagedDatabaseContract storage.test TestAnalyticsOperationsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAnalyticsOperationsRestoreSource -RestoredTest TestAnalyticsOperationsRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestEditorialHistoryContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestEditorialHistoryRestoreSource -RestoredTest TestEditorialHistoryRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPSharedDraftContract -RestoredTest TestRemoteMCPSharedDraftRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPEditorialReferencesContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPAuthorityContract -Required
                }
                if ($MCPSharedDraftsPart -notin @('storage','remaining')) {
                    Invoke-ManagedDatabaseContract httpapi.test TestAnalyticsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAnalyticsOperationsMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestRemoteMCPReadOnlyConsentHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPConsentContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPAdvertisedScopesContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPNativeProtocolContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPWorkflowContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPHistoryProtocolContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPersonalKeyHTTPContract -Required
                }
                continue
            }
            if ($RemoteMCPOnly) {
                Invoke-ManagedDatabaseContract storage.test TestRemoteMCPAuthorityContract -Required
                Invoke-ManagedDatabaseContract storage.test TestRemoteMCPRestoreSource -RestoredTest TestRemoteMCPRestored -Required
                Invoke-ManagedDatabaseContract app.test TestRemoteMCPConsentContract -Required
                Invoke-ManagedDatabaseContract app.test TestRemoteMCPAdvertisedScopesContract -Required
                Invoke-ManagedDatabaseContract app.test TestRemoteMCPStrictHTTP11Contract -Required
                continue
            }
            if ($AdminExtensionOnly) {
                Invoke-ManagedDatabaseContract storage.test TestModuleAdminContextContract -Required
                Invoke-ManagedDatabaseContract app.test TestModuleManagementCLIHTTPContract -Required
                continue
            }
            if ($PersonalKeysOnly) {
                Invoke-ManagedDatabaseContract storage.test TestPersonalKeyContract -RestoredTest TestPersonalKeyRestored -Required
                if ($PersonalKeysPart -ne 'authority') {
                    Invoke-ManagedDatabaseContract storage.test TestPersonalKeyMaintenanceContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPersonalKeyHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPersonalKeyMCPToolsHTTPContract -Required
                }
                continue
            }
            if ($EditorialAuthorityOnly) {
                if ($EditorialAuthorityPart -ne 'http') {
                    Invoke-ManagedDatabaseContract storage.test TestEditorialAuthorityContract -RestoredTest TestEditorialAuthorityRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestIssuerProofContract -Required
                }
                if ($EditorialAuthorityPart -ne 'storage') {
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialAuthorityHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorFieldsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestIssuerProofHTTPContract -Required
                }
                continue
            }
            if ($CommerceOrdersOnly) {
                Invoke-ManagedDatabaseContract storage.test TestCommercePreparedOrderContract -RestoredTest TestCommercePreparedOrderRestored -Required
                continue
            }
            if ($CommerceQuotesOnly) {
                Invoke-ManagedDatabaseContract storage.test TestCommerceQuoteContract -RestoredTest TestCommerceQuoteRestored -Required
                Invoke-ManagedDatabaseContract storage.test TestManagementPublicLockOrderContract -Required
                continue
            }
            if ($ModuleManagementOnly) {
                Invoke-ManagedDatabaseContract storage.test TestModuleAdminContextContract -Required
                Invoke-ManagedDatabaseContract storage.test TestCatalogOfferLegacyUpgradeContract -RestoredTest TestCatalogOfferLegacyRestored -Required
                Invoke-ManagedDatabaseContract storage.test TestAggregateListingContract -Required
                Invoke-ManagedDatabaseContract app.test TestModuleManagementCLIHTTPContract -Required
                Invoke-ManagedDatabaseContract app.test TestProductReferencePickerContract -Required
                Invoke-ManagedDatabaseContract storage.test TestModuleJobAggregateContract -Required
                Invoke-ManagedDatabaseContract app.test TestModuleJobAggregatePublicViewContract -Required
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                Invoke-ContractBinary storage.test TestModuleManagementContract -RequireAll
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Module management native dump or restore failed for $imageName." }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
                $env:PRESSPROUT_TEST_RESTORED = '1'
                Invoke-ContractBinary storage.test TestModuleManagementRestored -RequireAll
                $env:PRESSPROUT_TEST_RESTORED = $null
                continue
            }
            if ($DocumentationImportOnly) {
                Invoke-ManagedDatabaseContract app.test TestDocumentationImportCLIContract -Required
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                Invoke-ContractBinary storage.test TestDocumentationImportContract -RequireAll
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Documentation import native dump or restore failed for $imageName." }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
                $env:PRESSPROUT_TEST_RESTORED = '1'
                Invoke-ContractBinary storage.test TestDocumentationImportRestored -RequireAll
                $env:PRESSPROUT_TEST_RESTORED = $null
                continue
            }
            if ($MeasurementOnly) {
                if ($MeasurementPart -in @('all','storage')) {
                    Invoke-ManagedDatabaseContract storage.test TestMeasurementSettingsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestConsentStorageContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestConsentUntilChangeContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSharedRestoreEpochContract -Required
                }
                if ($MeasurementPart -in @('all','host')) {
                    Invoke-ManagedDatabaseContract httpapi.test TestMeasurementHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestConsentHTTPContract -Required
                }
                if ($MeasurementPart -in @('all','host','public-backup')) {
                    Invoke-ManagedDatabaseContract app.test TestConsentPublicContract -Required
                    Invoke-ManagedDatabaseContract app.test TestAnalyticsAndConsentExclusionsPublicContract -Required
                    Invoke-BackupCLIContract TestConsentBackupContract
                }
                continue
            }
            if ($BuiltinModulesOnly) {
                if ($BuiltinModulesPart -eq 'all') {
                    Invoke-ManagedDatabaseContract storage.test TestBuiltinModuleContract -Required
                }
                Invoke-ManagedDatabaseContract storage.test TestBuiltinModuleMigrationContract -Required
                if ($BuiltinModulesPart -ne 'announcements' -and -not $isPostgres) {
                    Invoke-ManagedDatabaseContract storage.test TestMySQLPublicDownloadMigrationRecoveryContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMySQLMigrationStepRetryContract -Required
                }
                Invoke-ManagedDatabaseContract httpapi.test TestBuiltinModuleHTTPContract -Required
                if ($BuiltinModulesPart -eq 'analytics') {
                    Invoke-ManagedDatabaseContract storage.test TestAnalyticsContract -Required
                    continue
                }
                Invoke-ManagedDatabaseContract app.test TestBuiltinModuleCLIContract -Required
                Invoke-ManagedDatabaseContract app.test TestConsentPublicContract -Required
                Invoke-ManagedDatabaseContract app.test TestAnalyticsAndConsentExclusionsPublicContract -Required
                continue
            }
            if ($SearchSettingsOnly) {
                Invoke-ManagedDatabaseContract httpapi.test TestSearchSettingsHTTPContract -Required
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                Invoke-ContractBinary storage.test TestSearchSettingsContract -RequireAll
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Search settings native dump or restore failed for $imageName." }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
                $env:PRESSPROUT_TEST_RESTORED = '1'
                Invoke-ContractBinary storage.test TestSearchSettingsRestored -RequireAll
                $env:PRESSPROUT_TEST_RESTORED = $null
                continue
            }
            $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
            if ($ScaleItems -gt 0) {
                $env:PRESSPROUT_SCALE_ENFORCE_WRITES = if ($EnforceWriteBudgets) { '1' } else { '0' }
                $env:PRESSPROUT_SCALE_TYPES = "$ScaleTypes"
                $env:PRESSPROUT_SCALE_ITEMS = "$ScaleItems"
                $env:PRESSPROUT_SCALE_MYSQL_PROFILE = if ($ProfileMySQLWrites -and $databaseEngine -eq 'mysql') { '1' } else { '0' }
                Invoke-ContractBinary storage.test TestStorageScale
            } else {
                $env:PRESSPROUT_TEST_UPGRADE = '1'
                foreach ($upgradeTest in $UpgradeContract) {
                    Invoke-ManagedDatabaseContract storage.test $upgradeTest -Upgrade
                }
                $env:PRESSPROUT_TEST_UPGRADE = '0'
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                Invoke-ContractBinary storage.test TestStorageContract
                if (-not $RestoredOnly) {
                    foreach ($serviceTest in $ServiceContract) {
                        if ($serviceTest -eq 'TestImageJobContract') {
                            Invoke-ManagedDatabaseContract storage.test $serviceTest -RestoredTest TestRestoredImageJobContract -Required
                        } else {
                            Invoke-ManagedDatabaseContract storage.test $serviceTest
                        }
                    }
                    if ($fullRun) {
                        Invoke-ManagedDatabaseContract httpapi.test TestMailTemplatesHTTPContract -Required
                        foreach ($freshTest in Get-Content -LiteralPath (Join-Path $PSScriptRoot 'storage-fresh.txt')) {
                            Invoke-ManagedDatabaseContract storage.test $freshTest -Required
                        }
                        foreach ($entry in Get-Content -LiteralPath (Join-Path $PSScriptRoot 'contracts-fresh.txt')) {
                            $package, $freshTest = $entry -split ' '
                            Invoke-ManagedDatabaseContract "$package.test" $freshTest -Required
                        }
                        Invoke-ManagedDatabaseContract app.test TestResponsiveImagesHTTPContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestPublicAggregateSnapshotContract -Required
                        Invoke-ManagedDatabaseContract app.test TestPublicAggregateViewsHTTPContract -RestoredTest TestPublicAggregateViewsRestored -Required
                        Invoke-ManagedDatabaseContract app.test TestCatalogPublicViewsHTTPContract -Required
                        Invoke-ManagedDatabaseContract app.test TestUpgradePlanCLIContract -Required
                        Invoke-ManagedDatabaseContract httpapi.test TestPostmarkWebhookStorageContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestPostmarkEventContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestPostmarkEventFactsAndExpiry -Required
                        Invoke-ManagedDatabaseContract storage.test TestPostmarkEventRestoreSource -RestoredTest TestPostmarkEventRestored -Required
                        Invoke-ManagedDatabaseContract mail.test TestSendGridWorkerContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestSendGridReceiptRestoreSource -RestoredTest TestSendGridReceiptRestored -Required
                        Invoke-ManagedDatabaseContract mail.test TestMailgunWorkerContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestMailgunReceiptRestoreSource -RestoredTest TestMailgunReceiptRestored -Required
                        Invoke-ManagedDatabaseContract storage.test TestMailReceiptContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestMailReceiptFailures -Required
                        Invoke-ManagedDatabaseContract storage.test TestMailReceiptRestoreSource -RestoredTest TestMailReceiptRestored -Required
                    }
                    if ($env:PRESSPROUT_TEST_ASSISTANT_MEDIA_SCALE -eq '1') {
                        Invoke-ManagedDatabaseContract storage.test TestAssistantMediaCandidatePlans -Required
                        Invoke-ManagedDatabaseContract storage.test TestImageDescriptionSearchPlans -Required
                    }
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialReviewHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestEditorialReviewOperationsAuthorityContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestReviewQueueReleaseConcurrencyContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestReviewQueueCommentsAuthorityContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialReviewOperationsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestTranslationDiscoveryHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSiteUsersHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditingPresenceHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestBuiltinModuleHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestManagedThemeActivationContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAreaRoleCapabilityRange -Required
                    Invoke-ManagedDatabaseContract storage.test TestStorageSearchProjectionContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestWordPressFeedIdentityContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestArticleExcerptContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestImageDescriptionRestoreChecks -Required
                    Invoke-ManagedDatabaseContract storage.test TestUserManagerScopeContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestRoleDiscoveryHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestThemeManagementHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestPreparedThemeDevelopmentContract -Required
                    Invoke-ManagedDatabaseContract app.test TestThemeExamplesPublicationContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSEONoIndexTypesContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestNewsSitemapContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestNewsSitemapShardCapacity -Required
                    Invoke-ManagedDatabaseContract storage.test TestDownloadTransferLimitContract -Required
                    Invoke-ManagedDatabaseContract app.test TestNewsPublishingSEOContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSiteOptionPagesContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSiteOptionPagesHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestTypeFieldsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSiteOptionDefinitionHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorFieldsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDownloadDeskHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDownloadEditHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSecurityHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestNotifySecurityHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestBlockPatternsHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPurgeContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPrivateBlobReleaseContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestLifecycleHTTPContract -Required
                    Invoke-ManagedDatabaseContract downloads.test TestMediaPruneContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAnalyticsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAnalyticsOperationsMCPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPatternRedirectContract -Required
                    Invoke-ManagedDatabaseContract app.test TestPatternRedirectHTTPAndCLIContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPatternRedirectPublishedTarget -Required
                    Invoke-ManagedDatabaseContract app.test TestDownloadBundleContract -Required
                    Invoke-ManagedDatabaseContract app.test TestMailFailureAlertsContract -Required
                    Invoke-ManagedDatabaseContract app.test TestDownloadAccountQuotaHTTPAndCLIContract -Required
                    Invoke-ManagedDatabaseContract app.test TestDownloadPackagePasswordHTTPAndCLIContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestTaxonomyFieldsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestTaxonomyFullSnapshotAndConflictFence -Required
                    Invoke-ManagedDatabaseContract app.test TestTaxonomyFieldEditionsCLIAndHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestUserFieldsContract -Required
                    Invoke-ManagedDatabaseContract app.test TestUserFieldEditionsCLIAndHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestFieldRowBlockContract -Required
                    Invoke-ManagedDatabaseContract app.test TestArticleLanguageFallbackHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestFieldRowSearchContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestFieldColorContract -Required
                    Invoke-ManagedDatabaseContract app.test TestWordPressEventFeedHTTPAndCLIContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialProviderDiagnosticsHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestNetworkDirectoryContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestNetworkProvisionContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestNetworkDirectoryHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestFederatedIdentityContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestFederatedSignInHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAccountIdentityHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestNetworkProvisionCLIContract -Pair -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialMediaRightsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialWritingGuideHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialWritingGuideLocaleHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestExternalEditorialHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestExternalEditorialArtworkHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialSEODraftHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSiteSEOHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestSVGRenditionContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSVGMediaHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestSVGImagePublicationContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicVideoContract -RestoredTest TestPublicVideoRestored -Required
                    Invoke-ManagedDatabaseContract app.test TestVideoPublicationContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestVideoMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestArticleSEOFocusHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestReadingSettingsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestReadingSiteProfileHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestUnifiedAddressLayerContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestUnifiedAddressLayerHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardensCoreContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensCoreHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardenMoveAndTaxonomyContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMultiGrantsStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestMultiGrantsHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardenMenusSectionsLookStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardenMenusSectionsLookHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardenRolesAndSharedFieldsStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardenRolesAndSharedFieldsHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardenMediaFormsImportStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardenMediaFormsImportHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardenCopyStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardenCopyHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGardensPublicMediaContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensAccessContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensArticleRedirectsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensReservedPathsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensFormsSubmissionsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensPageTreeContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensMCPErgonomicsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensSitemapContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensPublicURLContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensCanonicalTargetContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensCampaignContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGardensMediaScopeContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestLongAddressRetentionContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestLivePagePicturesContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestOneLanguageAgentMediaContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAgentPublishRequestValidationContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRebuildRenditionsCLIContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestEditorSearchTargetsPreviewContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestMenusTranslationsAndPathsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestCampaignsRetiredFieldsOpsContract -Required
                    # Personal integration keys keep lifecycle, native authority and restore evidence isolated.
                    Invoke-ManagedDatabaseContract storage.test TestPersonalKeyContract -RestoredTest TestPersonalKeyRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestPersonalKeyMaintenanceContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPersonalKeyHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPersonalKeyMCPToolsHTTPContract -Required
                    # Session-fenced saved-draft storage, private HTTP release and native restore.
                    Invoke-ManagedDatabaseContract storage.test TestEditorialAuthorityContract -RestoredTest TestEditorialAuthorityRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestIssuerProofContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialAuthorityHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestIssuerProofHTTPContract -Required
                    # Cross-language reader search owns three independent fixtures.
                    Invoke-ManagedDatabaseContract storage.test TestSearchLanguagesContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSearchLanguagesHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestSearchLanguagesEvaluationContract -Required

                    # Public documentation identities must also survive native restore.
                    Invoke-ManagedDatabaseContract storage.test TestPublicDocumentationContract -RestoredTest TestPublicDocumentationRestored -Required
                    Invoke-ManagedDatabaseContract app.test TestPublicDocumentationAPIContract -Required

                    # Crawler readiness reports configuration without probing the public origin.
                    Invoke-ManagedDatabaseContract httpapi.test TestCrawlerReadinessHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestCrawlerReadinessSiteContract -Required

                    # Anonymous public content owns independent publication snapshots.
                    Invoke-ManagedDatabaseContract storage.test TestPublicContentContract -Required
                    Invoke-ManagedDatabaseContract app.test TestPublicContentAPIContract -Required

                    # Documentation drafts and command registration own independent fixtures.
                    Invoke-ManagedDatabaseContract storage.test TestDocumentationImportContract -Required
                    Invoke-ManagedDatabaseContract app.test TestDocumentationImportCLIContract -Required

                    # Repository-authored packages share the native promotion engine.
                    Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackageContract -RestoredTest TestRepositoryContentPackageRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackageLargeBaselineContract -RestoredTest TestRepositoryContentPackageLargeBaselineRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestRepositoryContentPackagePurgeRaceContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRepositoryContentPackageCLIContract -Required

                    # Generic content-package language grouping uses native revisions and journals.
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationContract -RestoredTest TestContentPromotionTranslationRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationRetirementContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationBudgetContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentPromotionTranslationReferencesContract -Required
                    Invoke-ManagedDatabaseContract app.test TestContentPackageTranslationCLIContract -Required

                    # Remote delegation requires scoped authority, consent, and restore disarm.
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPSharedDraftContract -RestoredTest TestRemoteMCPSharedDraftRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPEditorialReferencesContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPAuthorityContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestRemoteMCPRestoreSource -RestoredTest TestRemoteMCPRestored -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestRemoteMCPReadOnlyConsentHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPNativeProtocolContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPWorkflowContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPHistoryProtocolContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPConsentContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPAdvertisedScopesContract -Required

                    # Agent connections: who may connect, lifetime, sign-out everywhere, the approval inbox and downgrades.
                    Invoke-ManagedDatabaseContract storage.test TestAgentConnectionContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAgentConnectionLifetimeContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAgentRequestContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPersonalKeyMCPSessionContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAgentMigrationsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAgentApprovalInboxHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestRemoteMCPStrictHTTP11Contract -Required

                    # Optional commerce proves authorized owned module transactions.
                    Invoke-ManagedDatabaseContract storage.test TestAggregateListingContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestModuleAdminContextContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestCatalogOfferLegacyUpgradeContract -RestoredTest TestCatalogOfferLegacyRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestModuleManagementContract -Required
                    Invoke-ManagedDatabaseContract app.test TestModuleManagementCLIHTTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestProductReferencePickerContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestCommerceQuoteContract -RestoredTest TestCommerceQuoteRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestCommercePreparedOrderContract -RestoredTest TestCommercePreparedOrderRestored -Required
                    Invoke-ManagedDatabaseContract storage.test TestManagementPublicLockOrderContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestModuleJobAggregateContract -Required
                    Invoke-ManagedDatabaseContract app.test TestModuleJobAggregatePublicViewContract -Required

                    Invoke-ManagedDatabaseContract httpapi.test TestFormSubmissionHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestFormSubmissionExportContract -Required
                    Invoke-ManagedDatabaseContract app.test TestFormNotificationCLIAndHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestFormNotificationContract -Required
                    Invoke-ManagedDatabaseContract app.test TestSiteInitCLIContract -Required
                    Invoke-ManagedDatabaseContract app.test TestManualSiteInitCLIContract -Required
                    Invoke-ManagedDatabaseContract provideranalytics.test TestGoogleDashboardContract -Required
                    Invoke-ManagedDatabaseContract provideranalytics.test TestRefreshMetricsCacheContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestRevisionPruneContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestManagedAccountRecoveryFenceContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestDiscussionOperationsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDiscussionOperationsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestReviewQueueCommentsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicHeadlessNavigationContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicContentSearchContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestConsentHistoryPages -Required
                    Invoke-ManagedDatabaseContract storage.test TestConsentUntilChangeContract -Required
                    Invoke-ManagedDatabaseContract app.test TestConsentPublicContract -Required
                    Invoke-ManagedDatabaseContract app.test TestAnalyticsAndConsentExclusionsPublicContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestAnalyticsRetention -Required
                    Invoke-ManagedDatabaseContract storage.test TestTransferOwnerContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestImportJobsContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestRoutingHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestSettingsToolsHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDisabledWebhookStorageContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDiagnosticReadsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGeneralSettingsOperationsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPublicationOperationsHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestTaxonomyDeleteHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestWebhookSubscriptionRetryContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestWebhookDeliveryRecordContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestPinnedSectionQualityHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestGeoIPLicenseKeyRemovalContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestWebhookSecretUpgradeContract -Required
                    Invoke-ManagedDatabaseContract app.test TestWebhookDeploymentKeyContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentLibraryContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestContentOverviewContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGeneralSettingsConcurrentFirstSaveContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGeneralSettingsOperationsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestGeneralSettingsPreservesSessionEmailContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestNavigationLocationOperationsContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPendingAdminEmailContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicFieldContentContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicFilteredSearchContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPublicationUnknownCommitContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestTagMergeSchedulesContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestTaxonomyDeletePartialAndRevocation -Required
                    if (-not $isPostgres) {
                        Invoke-ManagedDatabaseContract storage.test TestMySQLPublicDownloadMigrationRecoveryContract -Required
                        Invoke-ManagedDatabaseContract storage.test TestMySQLMigrationStepRetryContract -Required
                    }
                    Invoke-ManagedDatabaseContract app.test TestBuiltinModuleCLIContract -Required
                    Invoke-ManagedDatabaseContract app.test TestCustomBlockHTTPIntegration -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialAIHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialRichTextHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestSavedAIInsertionHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestClassicImageReviewHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestHTMLFragmentConversionHTTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestHTMLConversionHTTPMCPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestEditorialAIComposeHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestPrivateMediaPreviewHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestImageGenerationHTTPContract
                    Invoke-ManagedDatabaseContract httpapi.test TestAIMediaHTTPContract
                    Invoke-ManagedDatabaseContract app.test TestArticlePasswordPublicContract -Required
                    Invoke-ManagedDatabaseContract app.test TestImageSitemapPublicationContract
                    Invoke-ManagedDatabaseContract app.test TestPublicBreadcrumbs
                    Invoke-ManagedDatabaseContract app.test TestPublicSiteSEOContract
                    Invoke-ManagedDatabaseContract app.test TestSelfAccountExportHTTPContract
                    Invoke-ManagedDatabaseContract storage.test TestPasswordRecoveryContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestAccountInvitationContract -Required
                    Invoke-ManagedDatabaseContract app.test TestAccountInvitationHTTPAndSMTPContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestDeskUsersHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestUserRecoveryCodesContract -Required
                    Invoke-ManagedDatabaseContract httpapi.test TestRecoveryCodesHTTPContract -Required
                    Invoke-ManagedDatabaseContract storage.test TestPasswordRecoveryRestoreContract -Required
                    Invoke-ManagedDatabaseContract app.test TestPasswordRecoveryHTTPAndSMTPContract -Required
                    Invoke-ManagedDatabaseContract app.test TestAccountErasureCLIContract
                    foreach ($editorialTest in @('TestScheduledPublicationHTTPContract','TestQualitySweepCLIContract','TestChangedQualitySweepCLIContract','TestQualitySweepPinnedSectionContract','TestWordPressClassicReviewContract','TestACFBodyReviewContract')) {
                        Invoke-ManagedDatabaseContract app.test $editorialTest
                    }
                    # Exercise each transfer across its own pair of installations.
                    foreach ($transferTest in @('TestContentPackageCLIContract','TestContentSyndicationCLIContract')) {
                        Invoke-ManagedDatabaseContract app.test $transferTest -Pair
                    }
                    foreach ($predecessorVersion in @('1.1.0','1.2.0')) {
                        $env:PRESSPROUT_TEST_RESOURCE_TOOLS_PREDECESSOR = $predecessorVersion
                        foreach ($predecessorState in @('enabled','disabled')) {
                            $env:PRESSPROUT_TEST_RESOURCE_TOOLS_UPGRADE = $predecessorState
                            Invoke-ManagedDatabaseContract resourcetools.test TestResourceToolsPackageUpgrade -Required
                        }
                    }
                    $env:PRESSPROUT_TEST_RESOURCE_TOOLS_UPGRADE = $null
                    $env:PRESSPROUT_TEST_RESOURCE_TOOLS_PREDECESSOR = $null
                }
                $env:PRESSPROUT_TEST_DSN = $dsnBase + $fixtureDB + $dsnSuffix
                $env:PRESSPROUT_TEST_DATABASE = $fixtureDB
                $env:PRESSPROUT_TEST_PRIVATE_FILES = '/tmp/pressprout-private-source'
                Invoke-ContractBinary app.test TestSeedPrivateRestore
            }
            $env:PRESSPROUT_TEST_BACKUP_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
            if ($ScaleItems -gt 0) {
                docker exec $containerID sh -ec $createRestored
                if ($LASTEXITCODE -ne 0) { throw "Could not create scale restore target for $imageName." }
                Invoke-ContractBinary app.test TestScaleBackupCLI
            } else {
                $restoreTimer = [Diagnostics.Stopwatch]::StartNew()
                docker exec $containerID sh -ec $restore
                if ($LASTEXITCODE -ne 0) { throw "Backup or restore failed for $imageName." }
                Write-Host ("Native dump and restore took {0:N1}s" -f $restoreTimer.Elapsed.TotalSeconds)
            }
            $env:PRESSPROUT_TEST_DSN = $dsnBase + 'pressprout_restore' + $dsnSuffix
            $env:PRESSPROUT_TEST_RESTORED = '1'
            $env:PRESSPROUT_TEST_DATABASE = 'pressprout_restore'
            if ($ScaleItems -gt 0) {
                Invoke-ContractBinary storage.test TestStorageScaleRestored
            } else {
                # Restore the filesystem backup to a distinct location so the
                # verifier cannot accidentally succeed using the original files.
                docker exec $containerID cp -a /tmp/pressprout-private-source /tmp/pressprout-private-restored
                if ($LASTEXITCODE -ne 0) { throw 'Could not restore the private files fixture.' }
                $env:PRESSPROUT_TEST_PRIVATE_FILES = '/tmp/pressprout-private-restored'
                Invoke-ContractBinary app.test TestVerifyPrivateRestored
                Invoke-ContractBinary storage.test TestStorageRestored
                # The restored database is verified now, so one failure need not hide the later contracts.
                Invoke-IndependentContract app.test TestStorageDemo
                Invoke-IndependentContract app.test TestPublicSite
                Invoke-IndependentContract app.test TestAdminSite
                Invoke-IndependentContract app.test TestModuleLifecycleCLI
                Invoke-IndependentContract app.test TestModuleBlocksCLIContract
                Invoke-IndependentContract app.test TestModuleFieldsCLIContract
                Invoke-IndependentContract app.test TestRevisionHistoryContract
                # The bilingual timeline holds a journal lock to stop a real
                # worker between the durable lease and its first journal write.
                Invoke-IndependentContract app.test TestBilingualPublicationWorkerRestart
                Invoke-IndependentContract importer.test TestACFNestedDatabaseContract
                Invoke-IndependentContract importer.test TestACFGalleryDatabaseContract
                Invoke-IndependentContract importer.test TestACFPostObjectDatabaseContract
                Invoke-IndependentContract importer.test TestCrossTemplatePostObjectCycleDatabaseContract
                Invoke-IndependentContract importer.test TestACFReferenceListDatabaseContract
                Invoke-IndependentContract importer.test TestACFPostTaxonomyDatabaseContract
                Invoke-IndependentContract app.test TestMediaContract
                Invoke-IndependentContract app.test TestWordPressUploadsCLIContract
                Invoke-IndependentContract app.test TestWordPressTaxonomyCLIContract
                Invoke-IndependentContract app.test TestWordPressBilingualTermCLIContract
                Invoke-IndependentContract app.test TestWordPressAttributionCLIContract
                Invoke-IndependentContract app.test TestWordPressDiscussionCLIContract
                Invoke-IndependentContract app.test TestVisitorDiscussionContract
                Invoke-IndependentContract app.test TestWordPressSEOImportContract
                Invoke-IndependentContract app.test TestWordPressListImportContract
                Invoke-IndependentContract app.test TestWordPressRedirectCSVContract
                Invoke-IndependentContract app.test TestNotFoundMonitorCLIContract
                Invoke-IndependentContract app.test TestNotFoundCSVExportContract
                Invoke-IndependentContract app.test TestTaxonomyAliasOperatorContract
                Invoke-IndependentContract app.test TestTaxonomyTranslationOperatorContract
                Invoke-IndependentContract app.test TestFeaturedImagePublicationContract
                Invoke-IndependentContract app.test TestInlineImagePublicationContract
                Invoke-IndependentContract app.test TestImageGalleryPublicationContract
                Invoke-IndependentContract app.test TestMailOperatorContract
                Invoke-IndependentContract app.test TestDownloadStatisticsHTTPAndCLIContract
                Invoke-ManagedDatabaseContract app.test TestWorkerOnceDurableJobsContract -Required
                Invoke-ManagedDatabaseContract app.test TestDownloadTransferQuotaContract -Required
                Invoke-ManagedDatabaseContract app.test TestDownloadS3MirrorContract -Required
                Invoke-ManagedDatabaseContract app.test TestMailRoutingCLIContract -Required
                if ($isPostgres) {
                    Invoke-ManagedDatabaseContract mail.test TestPostmarkWorkerContract -Required
                    Invoke-ManagedDatabaseContract mail.test TestSiteRoutesBuiltinFallbackWorkerContract -Required
                    # The gate contract opens its sites by name, and the container has no DNS.
                    docker exec $containerID sh -c "echo '127.0.0.1 desk.localhost public.localhost' >> /etc/hosts"
                    if ($LASTEXITCODE -ne 0) { throw 'Could not name the sites of the gate contract.' }
                    Invoke-ManagedDatabaseContract app.test TestAegrailGateHTTPStack -Required
                    Invoke-ManagedDatabaseContract storage.test TestMigratePostgresRecoversDirty -Required
                    Invoke-ManagedDatabaseContract storage.test TestTaxonomyDeleteAuthorityRevokedBeforeRelease -Required
                }
                Invoke-ManagedDatabaseContract app.test TestSiteDiscussionFeedContract -Required
                Invoke-BackupCLIContract
                Invoke-BackupCLIContract TestBackupDuringEditsContract
            }
        } finally {
            if ($managedDatabases.Created -gt 0) {
                Write-Host "Independent databases for ${imageName}: created=$($managedDatabases.Created) removed=$($managedDatabases.Removed)"
            }
            # One server at a time, as each engine's turn starts from an empty data directory.
            docker compose -p $engineProject -f $engineCompose rm --stop --force $service | Out-Host
        }
    }
    if ($failedContracts.Count -gt 0) {
        throw ("Independent storage contracts failed: " + ($failedContracts -join ', '))
    }
} finally {
    # Runs on failure and on Ctrl+C too. Remove the test containers, their
    # tmpfs data and the temporary binaries. Keep Docker images and volumes.
    if ($engineLock) {
        docker compose -p $engineProject -f $engineCompose down --remove-orphans | Out-Host
        if ($LASTEXITCODE -ne 0) { Write-Warning "Could not remove the $engineProject test containers. Run docker compose -p $engineProject -f $engineCompose down --remove-orphans" }
        if ($devContainer) {
            docker compose -p devhelper exec -T -u dev dev rm -rf $devBuildDir
            if ($LASTEXITCODE -ne 0) { Write-Warning "Could not remove $devBuildDir from the dev container." }
        }
        $engineLock.Dispose()
        Remove-Item -LiteralPath $engineLockPath -ErrorAction SilentlyContinue
    }
    foreach ($key in $envKeys) { [Environment]::SetEnvironmentVariable($key, $savedEnv[$key], 'Process') }
    foreach ($testBinary in @($storageBin,$appBin,$httpBin,$importBin,$moduleBin,$mailBin,$downloadsBin,$providerAnalyticsBin,$workerBin,$priorLoader,$priorLibc)) {
        if ([IO.File]::Exists($testBinary)) { [IO.File]::Delete($testBinary) }
    }
    if ([IO.Directory]::Exists($buildDir)) { [IO.Directory]::Delete($buildDir) }
}
