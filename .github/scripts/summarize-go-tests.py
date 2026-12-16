#!/usr/bin/env python3
"""Verify mandatory regressions and report test names/statuses, never raw outputs.

Consumes go test -json from an ephemeral runner file. Unexpected test skips,
missing required tests, failed packages and incomplete streams fail the job.
Existing skips are visible, narrowly named exceptions; they are not successes.
"""

import argparse
import json
import os
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/abhinavxd/libredesk"
KNOWN_SKIPS = {
    (MODULE + "/internal/conversation", "TestServiceWorkflowRegistryQueryMatchesLocalExport"):
        "Optional private export comparison; required integration uses tracked SQL fixture.",
}
REGRESSION_FILES = (
    "cmd/oidc_security_test.go",
    "cmd/tag_security_test.go",
    "cmd/agent_roles_test.go",
    "internal/ai/toolstore_test.go",
    "internal/ai/tools_security_test.go",
    "cmd/learning_resilience_test.go",
    "internal/ai/provider_errors_test.go",
    "internal/ai/openai_security_test.go",
    "internal/ai/provider_api_security_test.go",
    "internal/ai/dynamic_model_test.go",
    "internal/ai/index_security_test.go",
    "internal/aiagent/recovery_security_test.go",
    "internal/auth/security_test.go",
    "internal/automation/validation_test.go",
    "internal/automation/security_postgres_test.go",
    "internal/business_hours/validation_test.go",
    "internal/dbutil/security_test.go",
    "internal/importer/security_test.go",
    "internal/inbox/channel/email/security_test.go",
    "internal/inbox/credential_security_test.go",
    "internal/notification/logging_security_test.go",
    "internal/oidc/security_test.go",
    "internal/role/security_postgres_test.go",
    "internal/role/validation_test.go",
    "internal/setting/credential_security_test.go",
    "internal/testutil/security_regressions_test.go",
    "internal/user/agent_roles_test.go",
    "internal/webhook/logging_security_test.go",
    "cmd/contact_note_access_test.go",
    "cmd/middleware_security_test.go",
    "internal/media/logging_security_test.go",
    "internal/template/logging_security_test.go",
    "internal/context_link/security_test.go",
    "internal/conversation/logging_security_test.go",
    "cmd/security_validators_test.go",
)
REVIEWED_GENERAL = {'cmd/learning_resilience_test.go': ['TestLearningStartupWithUnavailableSeparatePools',
                                     'TestLearningLocalInvalidConfigurationStillFailsClosed',
                                     'TestLearningAvailabilityLogsWhitelistStatesAndServices',
                                     'TestLearningPublisherConstructionFailureClosesLearningPool'],
 'internal/ai/provider_errors_test.go': ['TestProviderErrorSafeIdentity',
                                         'TestProviderTransportErrorSafeIdentity'],
 'internal/ai/openai_security_test.go': ['TestProviderHTTPFailuresDoNotLeak',
                                         'TestProviderInvalidResponsesDoNotLeak',
                                         'TestProviderRetryAndAdaptationRemainBounded',
                                         'TestProviderTransportAndCancellationDoNotLeak',
                                         'TestProviderSuccessAndLocalFailures',
                                         'TestProviderRequestEncodingAndEmbeddingSuccess'],
 'internal/ai/provider_api_security_test.go': ['TestProviderAPIErrorsDoNotLeak',
                                               'TestProviderAgentLogsDoNotLeak'],
 'internal/ai/dynamic_model_test.go': ['TestDynamicCompletionModelAndParameters',
                                       'TestCompletionRequiresConfiguredModelWithoutNetwork',
                                       'TestInvalidModelAndExplicitReasoningDoNotFallback',
                                       'TestNoHardcodedCompletionModelInBackend',
                                       'TestDynamicProviderPersistenceAndConcurrency'],
 'internal/ai/index_security_test.go': ['TestIndexFailuresKeepIdentityButNotPrivateDiagnostics'],
 'internal/aiagent/recovery_security_test.go': ['TestWorkerPanicDiagnosticsAndLifecycle'],
 'internal/auth/security_test.go': ['TestOIDCDiagnosticsExcludeProviderData'],
 'internal/automation/validation_test.go': ['TestAutomationWholeRecordValidation',
                                            'TestAutomationEvaluationLogsExcludeContent',
                                            'TestAutomationUIGroupValidation',
                                            'TestAutomationUIGroupEvaluation',
                                            'TestBestEffortActionFailureContinuesWithoutRetry'],
 'internal/automation/security_postgres_test.go': ['TestSecurityPostgresAutomationWrites',
                                                   'TestSecurityPostgresAutomationNullDescription'],
 'internal/business_hours/validation_test.go': ['TestBusinessHoursValidation'],
 'internal/dbutil/security_test.go': ['TestSafeDatabaseDiagnosticSinks'],
 'internal/importer/security_test.go': ['TestImportFailureAndPanicArePrivateInLogsAndStatus',
                                        'TestImporterCloseWaitsAndRejectsLateJobs'],
 'internal/inbox/channel/email/security_test.go': ['TestMailRequiredCredentialsFailBeforeTransport',
                                                   'TestMailTransportErrorsExcludePrivateServerResponses'],
 'internal/inbox/credential_security_test.go': ['TestCredentialDecryptionNeverBecomesUnauthenticated',
                                                'TestInboxAuthenticationSecretCannotRemainCiphertext'],
 'internal/notification/logging_security_test.go': ['TestNotificationWorkerDiagnosticsExcludeContent'],
 'internal/oidc/security_test.go': ['TestOIDCCredentialDecryptionIsAtomic'],
 'internal/role/security_postgres_test.go': ['TestSecurityPostgresRoleWritesAreAtomic'],
 'internal/role/validation_test.go': ['TestRoleValidationRejectsWholePermissionSetBeforeWrite'],
 'internal/setting/credential_security_test.go': ['TestSettingCredentialFailureDoesNotReturnCiphertext'],
 'internal/testutil/security_regressions_test.go': ['TestSecurityPostgresHistoricalValidation'],
 'internal/user/agent_roles_test.go': ['TestAgentRoleValidationCreateAndUpdate',
                                       'TestAgentRoleValidationRollsBackOnFailure'],
 'internal/webhook/logging_security_test.go': ['TestWebhookDiagnosticsExcludePayloadHeadersURLsAndBodies',
                                               'TestWebhookCorruptSigningSecretBlocksDeliverySet'],
 'cmd/contact_note_access_test.go': ['TestContactNoteAccessDenialDoesNotPersist',
                                     'TestIdempotentDeleteDenialPreservesState'],
 'cmd/middleware_security_test.go': ['TestCSRFDenialDoesNotLogTokenValues'],
 'internal/media/logging_security_test.go': ['TestStorageDiagnosticsExcludePrivateErrorsAndFilename',
                                             'TestMediaDatabaseFailuresArePrivateAtReturnAndLogSinks'],
 'internal/template/logging_security_test.go': ['TestRenderErrorsExcludePrivateContent'],
 'internal/context_link/security_test.go': ['TestCorruptContextLinkBatchFailsClosed',
                                            'TestCorruptContextLinkUpdateFailsBeforeDatabaseWrite'],
 'internal/conversation/logging_security_test.go': ['TestActionDiagnosticsExcludeUntrustedTypeAndValues',
                                                    'TestMessageDriverDiagnosticsExcludePrivateDetails'],
 'cmd/security_validators_test.go': ['TestSecurityRequestEnums'],
 'internal/ai/tools_security_test.go': ['TestCustomToolAuthFailsBeforeTransport',
                                        'TestCustomToolSuccessfulContracts',
                                        'TestCustomToolHTTPFailuresDoNotReachModel',
                                        'TestCustomToolTransportAndReadFailures',
                                        'TestCustomToolLocalFailuresAndLimits',
                                        'TestPrepareToolAuthRejectsMalformedConfiguration',
                                        'TestCustomToolAgentLoopDoesNotForwardFailureBody'],
 'internal/ai/toolstore_test.go': ['TestValidateToolInput',
                                   'TestPrepareToolAuthNewTool',
                                   'TestPrepareToolAuthEditKeepsDummyChangesOther',
                                   'TestPrepareToolAuthEditRemovesHeader',
                                   'TestMaskToolAuthMasksAllHeaders'],
 'cmd/agent_roles_test.go': ['TestAgentRequestsRejectEmptyRolesBeforeMutation'],
 'cmd/tag_security_test.go': ['TestSystemTagSecurityHTTPAssignments',
                              'TestSystemTagSecurityHTTPDefinitionsAndImport',
                              'TestSystemTagSecurityHTTPAIAndPrivateAccess',
                              'TestSystemTagSecurityRoleGrantHTTP'],
 'cmd/oidc_security_test.go': ['TestOIDCBlankNameRejectedBeforeDiscoveryAndPersistence']}

RACE_FILES = (
    "internal/learning/availability_test.go",
    "internal/learning/lifecycle_test.go",
)


def required_tests(suite):
    if suite == "general":
        paths = [ROOT / path for path in REGRESSION_FILES]
    elif suite == "learning":
        paths = sorted((ROOT / "internal/learning").glob("*_test.go"))
    else:
        paths = [ROOT / path for path in RACE_FILES]
    required = set()
    for path in paths:
        names = re.findall(r"^func (Test\w+)\(", path.read_text(), re.MULTILINE)
        if not names and suite != "learning":
            raise ValueError("Mandatory regression source contains no test functions")
        if suite == "general" and not set(REVIEWED_GENERAL[path.relative_to(ROOT).as_posix()]).issubset(names):
            raise ValueError("Missing reviewed security regression identity")
        package = MODULE + "/" + path.parent.relative_to(ROOT).as_posix()
        required.update((package, name) for name in names)
    if not required:
        raise ValueError("Empty mandatory regression inventory")
    return required


def summarize(suite, path):
    required = required_tests(suite)
    results, started, package_results = {}, set(), {}
    errors = []
    with path.open() as stream:
        for line in stream:
            event = json.loads(line)
            action, package, name = event.get("Action"), event.get("Package", ""), event.get("Test")
            if not name:
                if action in ("pass", "fail", "skip"):
                    package_results[package] = action
                continue
            key = (package, name)
            if action == "run":
                started.add(key)
            elif action in ("pass", "fail", "skip"):
                results[key] = action
                if action == "skip" and (suite != "general" or key not in KNOWN_SKIPS):
                    errors.append("Unexpected skipped test")
    if not package_results or any(status == "fail" for status in package_results.values()):
        errors.append("Failed package or missing package completion")
    if started - results.keys() or results.keys() - started:
        errors.append("Incomplete test stream")
    tested_packages = {key[0] for key in started | results.keys()}
    if any(package_results.get(package) not in ("pass", "fail") for package in tested_packages):
        errors.append("Missing tested package completion")
    if any(status == "fail" for status in results.values()):
        errors.append("Failed test")
    if any(results.get(key) != "pass" for key in required):
        errors.append("Mandatory regression did not pass")

    # Top-level identifiers come from Go source, not dynamic subtest payloads.
    top_level = {key: status for key, status in results.items() if "/" not in key[1]}
    lines = [f"## Go tests: {suite}", "", "| Package | Test | Result |", "| --- | --- | --- |"]
    for (package, name), status in sorted(top_level.items()):
        if not re.fullmatch(r"[A-Za-z0-9_./-]+", package) or not re.fullmatch(r"Test\w+", name):
            raise ValueError("Unexpected test identifier")
        lines.append(f"| `{package}` | `{name}` | {status.upper()} |")
    lines.extend(["", f"Required regression functions: {len(required)}."])
    print(f"{suite}: {len(top_level)} top-level tests, {len(required)} required regressions.")
    for key, status in sorted(results.items()):
        if status == "skip":
            reason = KNOWN_SKIPS.get(key, "Unexpected skip; job must fail")
            # Do not echo arbitrary subtest names or external output.
            print(f"SKIP {key[0]} / {key[1].split('/')[0]}: {reason}")
            lines.append(f"Skipped: {reason}")
    for package, status in sorted(package_results.items()):
        print(f"Package {package}: {status}")
    for package, name in sorted(required):
        if results.get((package, name)) != "pass":
            print(f"Required regression missing/failed: {package} / {name}")
    if errors:
        lines.extend(["", "**FAILED:** " + "; ".join(sorted(set(errors)))])
        print("FAILED: " + "; ".join(sorted(set(errors))))
    if os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("GITHUB_STEP_SUMMARY"):
        with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
            summary.write("\n".join(lines) + "\n")
    return bool(errors)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("general", "learning", "race"))
    parser.add_argument("results", type=Path)
    args = parser.parse_args()
    try:
        return summarize(args.suite, args.results)
    except (OSError, ValueError):
        # Input parse errors may contain arbitrary text. Only report a fixed category.
        print("FAILED: missing/invalid test stream or regression inventory")
        return True


if __name__ == "__main__":
    raise SystemExit(main())
