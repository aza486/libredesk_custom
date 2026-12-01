# Learning-Vertragstests ohne externe Workflows

Die regulären Go-Tests benötigen keine n8n-Exporte. `legacy_views.sql` und die
versionierten SQL-Dateien unter `../artifacts/` sind lokale Schema-/Retrievalverträge,
keine produktiven Workflowexporte.

`TestPostgresRetrievalAndV9PublicationContract` prüft tatsächliche Retrieval-Views,
die native Freigabe/Veröffentlichung, die Datenbankgrenzen für automatische
Stilbeispiele sowie die Schreibsperren für geprüfte Inhalte und ungeprüfte Fakten.

`TestPostgresV10PreparedDraftContract` verwendet einen kleinen synthetischen
Integrationsclient (`contract_fixture_test.go`). Dieser schreibt nur den
vorbereiteten Datenbankvorschlag mit Snapshot in einer Transaktion. Er bildet
keine Kandidatengenerierung, Workflowknoten, Modellprompts, Claim-/Finalize-SQL oder
Produktionsrouting nach. Geprüft werden das reale Schema, unveränderliche
Originaldaten, Review-API, Publikations-/Embeddingvalidierung, Retrieval,
Wiederholungen, parallele Eingaben und minimale Datenbankrechte. Die
Workflowimplementierung selbst ist damit ausdrücklich nicht verifiziert.

Lokaler Gesamtlauf mit zwei kurzlebigen PostgreSQL-/pgvector-Testcontainern:

```sh
LIBREDESK_TEST_DB_DSN='postgres://...@127.0.0.1:15439/libredesk?sslmode=disable' \
LIBREDESK_LEARNING_TEST_DSN='postgres://...@127.0.0.1:55437/learning_test?sslmode=disable' \
LIBREDESK_TEST_DB_CLEANUP=1 go test -count=1 ./...
```

Die Learning-Testdatenbank muss ausdrücklich `learning_test` an
`127.0.0.1:55437` sein; ihr Schema wird pro Test neu angelegt. Keine produktive
Datenbank verwenden.

## Optionale externe Integrationsprüfung

Die früheren JavaScript-Exportprüfungen liegen unverändert in ihrem fachlichen
Prüfzweck unter `../integration/workflow_exports.mjs`. Sie sind keine automatisch
entdeckte Testsuite und benötigen zwei ausdrücklich gesetzte Dateipfade:

```sh
LIBREDESK_N8N_WORKFLOW_V9_EXPORT=/tmp/sanitized-v9.json \
LIBREDESK_N8N_WORKFLOW_V10_EXPORT=/tmp/sanitized-v10.json \
node --test internal/learning/integration/workflow_exports.mjs
```

Die Dateien müssen bereits vorliegen, inaktiv und frei von Credentials sein.
Hierfür keine produktiven Workflows exportieren. Keine Exporte, Secrets oder
Produktionskonfigurationen in dieses Repository übernehmen. Ohne explizite
Dateipfade verweigert das Skript den Start; reguläre Tests sind davon unabhängig.

Die optionale Service-Mail-Exportprüfung außerhalb dieses Pakets verwendet ihren
bereits vorhandenen versionierten SQL-Vertrag für die reguläre Integration und
ist ebenfalls keine Exportvoraussetzung für die Testsuite.
