# PixelDesk v2.9.0 auf Linux amd64

Auf einer frischen dedizierten VM mit lokalem Docker Engine, Compose v2+, Bash, Python 3, psql, OpenSSL, curl, flock und aktueller authentifizierter GitHub CLI installieren. Für das Anonymizer-Image werden Python-Pakete und das Sprachmodell heruntergeladen. Alle Dienstports sind an Loopback gebunden. TLS-Reverse-Proxy und Firewall vor öffentlicher Nutzung selbst konfigurieren.

Die Release-Dateien aus dem offiziellen GitHub-Release beziehen. Im Downloadverzeichnis zuerst `sha256sum -c SHA256SUMS` ausführen. Diese Dateiprüfsummen sind unsigniert. Das Installationsskript prüft die GitHub-Image-Attestation gegen Digest und Quellcommit. Das Paket in ein dauerhaftes, nur dem Betreiber zugängliches Verzeichnis entpacken. In `pixeldesk/n8n/certs/custom.crt` das ausdrücklich freigegebene öffentliche CA-Zertifikat bereitstellen. Aus einer sauberen Shell ohne geerbte Anwendungs-, Compose- oder libpq-Konfiguration `./install.sh` ausführen. Das Skript benötigt Zugriff auf den lokalen Docker-Socket. Das private Verzeichnis state enthält die generierten Zugangsdaten einschließlich des initialen Systempassworts. Zugriff auf den Betreiber beschränken.

Unter localhost:9000 anmelden und den n8n-Owner über Loopback an Port 5678 einrichten. Private Workflow-Definitionen separat prüfen und ohne historische Zugangsdaten importieren. Neue eingeschränkte Principals aus state/roles.env entsprechend ihren Rollen zuordnen. SMTP, Learning-Clients, Webhooks und externe Provider erst nach vollständiger Konfiguration aktivieren. Vor einem erneuten Lauf dieselbe Installation und denselben Daemon verwenden.

## Repository-Umbenennung und historische Releases

Aktuelle Releases und Kandidaten verwenden das offizielle Repository
[aza486/pixeldesk](https://github.com/aza486/pixeldesk) und dessen
`release.yml` als Signer-Workflow. Das bereits veröffentlichte v2.9.0-Paket
enthält die historische Signer-Identität `aza486/libredesk_custom`.
Seine Attestation und die enthaltenen Installer-Befehle bleiben gültige
historische Nachweise. Für v2.9.0 das unveränderte veröffentlichte Paket verwenden.
Die Online-Prüfung mit dem alten Namen wurde nach der Umbenennung mit GitHub CLI
2.108.0 erfolgreich geprüft. Sie hängt weiterhin von der Auflösung des alten
Repository-Pfads durch GitHub ab. Falls diese nicht mehr funktioniert, muss die
Installation anhalten, bis die historische Attestation unabhängig verifiziert
werden kann. Die Prüfungen für neue Pakete verwenden ausschließlich den neuen
Repository-Namen; es gibt keinen automatischen Rückfall auf die alte Identität.


## Geführte logische Migration auf ein leeres Ziel

Dieser Quellstand ergänzt den Komfortaufruf:

```bash
sudo ./install.sh --migration
```

Der Aufruf verwendet unverändert `restore.py`. Er fragt das Exportverzeichnis und
Online-/Offline-Bezug ab. Online ist die Voreinstellung mit Attestationsprüfung und
Downloads. Offline werden die **vor dem Transfer unabhängig verifizierte**
Linux-amd64-Image-ID und die lokal geladene Referenz abgefragt. Für die Referenz
kann die bereits verifizierte ID übernommen werden; aus lokalen Tags oder
Image-Labels wird kein Vertrauensnachweis abgeleitet. Bereits übergebene Optionen
werden erhalten. Ohne Terminal vollständige Optionen mit `--restore` verwenden.
`--migration --help` zeigt die Optionen. Abbruch mit Strg+C ist möglich.

**Unterschied:** `--migration` beziehungsweise `--restore` importiert logische
Dumps und Dateien auf einen leeren, dedizierten Docker-Daemon und erhält die
Quarantäne. `--migrate --backup <neues-Verzeichnis>` ersetzt dagegen das Image einer
bestehenden lokalen Compose-Installation unter Erhalt ihrer Ressourcen und
vorheriger Kaltkopie. Es ist kein Serverumzug. `--upgrade` und `--rollback` bleiben
unverändert. `./install.sh` beziehungsweise `./install.sh --fresh` installiert
weiterhin mit leeren Geschäftsdaten.

Die folgenden Restore-Abschnitte gelten vollständig auch für `--migration`:
Paketidentität, leeres Ziel, unabhängiger Offline-Nachweis, Archivprüfung,
Bootstrap-Nachweis, Passwortrotation und Abschottung werden nicht umgangen.
Das Exportverzeichnis hat keinen automatisch geratenen Standardwert. Der
Komfortaufruf ist erst nach Integration und Veröffentlichung dieses Quellstands
Bestandteil eines freigegebenen Installationspakets.

## Backup, Update und Rollback

In einem Wartungsfenster Schreibzugriffe sperren und Anwendung, Worker und n8n anhalten. Beide PostgreSQL-Datenbanken samt Rollen sichern, konsistente Snapshots der Volumes einschließlich Redis und n8n-SQLite erstellen. Uploads, Konfiguration, CA, private Schlüssel und sämtliche state-Dateien verschlüsselt sichern. Aktuellen Digest, Compose-Projektnamen, Netzwerke, Images und Release-Paket protokollieren. Restore auf isolierter VM testen. Für ein Update zuerst einen Klon mit wiederhergestellten Daten und bisherigen Schlüsseln gegen das neue Release testen. Freigabe und Umschaltung manuell durchführen. Bei Schemaänderungen für den Rollback Daten, Images und Konfiguration gemeinsam auf den gesicherten Stand zurückbringen. Das Fresh-Install-Skript ist für Wiederholungen derselben Version vorgesehen.

## Abnahme auf der Test-VM

1. Unveränderten VM-Snapshot erstellen. Falsche Prüfsumme, fehlende CA, veränderten Digest und vorhandene gleichnamige Ressourcen einzeln testen. Jeder Fall muss vor Dienststart abbrechen.
2. Installation mit neuen Daten durchführen. Alle sechs Container prüfen. PixelDesk-Login, Systemtags, Redis, pgvector, Schema-Prüfung, n8n-Readiness und Anonymizer mit synthetischen Daten testen.
3. Ohne externe Zugangsdaten ein Testticket mit Upload anlegen. Getrennte Learning-/Publisher-Rechte prüfen. Privaten Testworkflow nur mit expliziter Freigabe aktivieren.
4. Installer erneut ausführen und VM neu starten. Schlüsselfingerprints, Daten, Upload, System-Login und Netzwerkzuordnung vergleichen.
5. Backup auf zweiter leerer VM vollständig wiederherstellen und Rollback einschließlich Postgres-Rollen und n8n-Schlüssel nachweisen. Laufzeiten, Digests und Ergebnisse ohne Secrets protokollieren.

## Paketbau zur VM-Abnahme vor dem Publish

Nach Integration des Publish-Workflows auf main einen frischen Stable-Kandidaten für diesen Commit bauen. In einem neuen, sauberen Checkout des offiziellen Repositorys den genehmigten vollständigen Commit auschecken. Eine aktuelle authentifizierte GitHub CLI mit Leserechten für Actions, Contents, Attestationen und Packages sowie Zugriff auf das GHCR-Image bereitstellen. Die Werte aus dem vom Maintainer geprüften Kandidatenlauf einsetzen.

```bash
export COMMIT='<vollständiger Kandidatencommit>' CANDIDATE='<Run-ID>'
export DIGEST='sha256:<genehmigter Registry-Digest>'
export VERSION="$(cat RELEASE_VERSION)" GITHUB_SHA="$(git rev-parse HEAD)"
test -z "$(git status --porcelain)" && test "$COMMIT" = "$GITHUB_SHA" || exit 1
export RUNNER_TEMP="$(mktemp -d)"
python3 .github/scripts/finalize_release.py && (cd dist-release && sha256sum -c SHA256SUMS)
```

Der Helfer prüft den noch freien Versionsnamen, den Kandidaten und seine Provenance und erzeugt das VM-Paket in dist-release. Das verifizierte Kandidatenarchiv im temporären Verzeichnis enthält den Trivy-Rohbericht. Auf die VM nur das geprüfte Paket übertragen und den oben beschriebenen Abnahmeplan ausführen.

## Fortsetzung nach unterbrochenem Publish

Der Maintainer ermittelt im ursprünglichen Publish-Run die genehmigten vier Eingaben und lädt dessen Artefakt stable-assets-RUN-ATTEMPT. Den Archiv-Digest mit der GitHub-Artefakt-API vergleichen und nach dem Entpacken SHA256SUMS prüfen. Bei abgelaufenem oder fehlendem Nachweis anhalten. Aktuellen geschützten main-SHA, Tag-Ziel, sieben Checks und Image-Attestation erneut für den genehmigten Commit prüfen. Bei jeder Abweichung anhalten.

1. Vorhandenes Tag v2.9.0 muss auf den genehmigten Commit zeigen. Fehlt nur der Entwurf, diesen mit `gh release create v2.9.0 --verify-tag --draft --title 'PixelDesk v2.9.0' --notes-file release-notes.md` erstellen. Einen vorhandenen Entwurf anhand Repository, Tag, Status und Notes identifizieren.
2. Bereits hochgeladene Assets herunterladen und byteweise mit dem verifizierten Artefakt vergleichen. Ausschließlich fehlende Dateien mit `gh release upload v2.9.0 DATEI` ergänzen. Unerwartete Dateien oder abweichende Bytes blockieren die Fortsetzung.
3. Den GHCR-Tag 2.9.0 prüfen. Nur bei eindeutig nachgewiesener Abwesenheit die Digest-Promotion aus dem Publish-Workflow einmal ausführen. Bei gleichem Digest direkt zur Verifikation gehen. Bei abweichendem Digest oder Registry-Fehler anhalten.
4. Vollständigen Asset-Satz, Notes, Tag-Ziel, aktuellen main und Registry-Digest unmittelbar vor Freigabe nochmals prüfen. Den verifizierten Entwurf mit `gh release edit v2.9.0 --draft=false` veröffentlichen. Ist das Release bereits öffentlich, nur dessen Ergebnis prüfen. Während der Fortsetzung alle parallelen Publish-Vorgänge ausschließen.

## Migration, Upgrade und Rollback auf dem Compose-Host

Auf dem dedizierten Testserver die Befehle **im Linux-Gast** ausführen. Auf Bare Metal gilt derselbe Ablauf. Ein externer VM-Snapshot ist eine zusätzliche Sicherungsmöglichkeit. Fresh-Installationen verwenden weiterhin `./install.sh --fresh`.

```bash
./install.sh --migrate --backup /mnt/backup/pixeldesk-vor-migration
./install.sh --upgrade --backup /mnt/backup/pixeldesk-vor-upgrade
./install.sh --rollback --backup /mnt/backup/pixeldesk-vor-upgrade
```

Voraussetzungen sind Linux amd64, lokales rootful Docker am Standard-Socket, Compose mit config --hash, Python 3, GNU tar mit ACL-/xattr-Unterstützung, findmnt, sha256sum und eine authentifizierte gh CLI mit Attestationsunterstützung. Als root in einer sauberen Shell arbeiten. Ein privates, verschlüsseltes Backupziel mit ausreichend freiem Platz außerhalb aller Quelldaten verwenden. Beim Rollback wird zusätzlich eine vollständige Sicherung des aktuellen Standes angelegt. Neben den Quelldaten Platz für die Wiederherstellung einplanen.

Vor der Bestätigung Wartungsfenster aktivieren, Zugriffe und externe Schreiber, Scheduler, Mail und Webhooks sperren. Der Installer unterstützt die sechs vorhandenen PixelDesk-/n8n-Container mit lokalen Bind-Mounts und lokalen Docker-Volumes. Prüfen, dass Datenbanken, SQLite, Redis, Uploads, Schlüssel, CA und private Workflows in diesen Mounts oder den gesicherten Compose-/Env-/state-Dateien liegen. Externe Datenbanken, Secret-Stores, ungemountete Nutzdaten im Container-Layer und zusätzliche Integrationsdienste benötigen eine gesondert koordinierte Sicherung. Bei externen PostgreSQL-Tablespaces oder verlinkten Daten außerhalb der erfassten Pfade vor der Migration anhalten.

Nach Versions- und Digest-Prüfung sowie expliziter Bestätigung stoppt der Installer zuerst Anwendung, n8n und Anonymizer, anschließend beide PostgreSQL-Instanzen und Redis. Die Kaltkopie umfasst Mount-Inhalte, Eigentümer, Rechte, Compose-Eingaben und das bisherige App-Image. Vergleiche der tar-Archive und SHA256SUMS müssen bestehen. Netzwerke und Volumes werden weiterverwendet. Für künftige Compose-Aufrufe den ausgegebenen Override zuletzt einbinden.

Bei Abbruch die Wartungssperre beibehalten. Vor abgeschlossenem Backup wurde die Anwendung noch nicht ersetzt. Nach Behebung des Sicherungsfehlers zuerst bestehende Datendienste, danach bisherige Schreibdienste starten. Für den geprüften Wiederherstellungspunkt --rollback verwenden. Er verlangt dieselbe Host-/Daemon- und Speicheridentität. Vor dem Restore sichert der Installer den verdrängten Zustand und legt bestehende Dateien separat ab. Bei unterbrochenem Restore Dienste gestoppt lassen, beide Sicherungen und das Log prüfen. Verschlüsselte Backups mit gesonderten Zugriffs- und Aufbewahrungsregeln verwalten.

Auf dem dedizierten Testserver mit synthetischen Daten Migration, Upgrade, absichtlich unterbrochenen App-Start und Rollback durchspielen. Vorher und nachher System-Login, Ticket und Upload, beide PostgreSQL-Kataloge, Redis, n8n-Workflow und Credential-Entschlüsselung sowie Netzwerk- und Volume-Identitäten vergleichen. Erst danach den Verkehr freigeben.

## Logischen Produktionsdatensatz in eine abgeschottete Testinstallation importieren

Im entpackten, verifizierten Release-Paket auf einer **leeren, dedizierten Linux-amd64-Docker-Instanz** als root ausführen. Docker Engine muss interne Bridge-Netze mit Gateway-Modus `isolated` unterstützen. Python ab 3.11 und aktuelles Docker Compose sind erforderlich. Die Eingaben müssen aus einem vertrauenswürdigen, gemeinsam konsistenten Export stammen: PostgreSQL-Custom-Dumps mit passenden pg_dumpall-Rollenskripten, SQLite als abgeschlossener Snapshot ohne ausstehendes WAL, normale Dateien/Verzeichnisse in den tar-Archiven. DB-Dumps und Rollenskripte sind privilegierte SQL-Eingaben. Platz für Quelldaten, extrahierte Dateien, Datenbanken, Indizes und WAL vorsehen.

```bash
./install.sh --restore --data-dir /mnt/geschuetzter-export
```

Der Import liest die Verzeichnisse libredesk, pg-n8n und n8n im vereinbarten Layout. Das Quellverzeichnis schreibgeschützt bereitstellen. Im Paket entsteht restore-state mit privater Konfiguration. Die ursprüngliche TOML bleibt dort als Referenz. Die aktive TOML nutzt die lokale DB und Redis sowie den ursprünglichen Anwendungsschlüssel. Importierte Login-Rollen erhalten neue lokale Passwörter (state/local-logins.json). n8n verwendet den Schlüssel aus seiner config; eine nichtleere separate Schlüsseldatei muss übereinstimmen. Schlüssel, Konfigurationen, das Paketverzeichnis und Exporte entsprechend schützen.

Für **Offline-Betrieb** auf einem vertrauenswürdigen Rechner das Release, den Registry-Digest, die Image-Attestation und den vollständigen Quellcommit prüfen. Image-ID aus den verifizierten Build-Metadaten gegen das per Digest gezogene Image prüfen. Diese ID unabhängig authentisch zur Zielinstanz übertragen. Das App-Image, die in beiden Paket-Compose-Dateien referenzierten PostgreSQL-, pgvector-, Redis- und n8n-Images sowie das vorab aus dem mitgelieferten Dockerfile gebaute Anonymizer-Image unter pixeldesk-restore-anonymizer:local bereitstellen. Beim pgvector-Image muss die vollständige Digest-Referenz lokal auflösbar sein. Dann:

```bash
./install.sh --restore --data-dir /mnt/geschuetzter-export --offline-image-id "$VERIFIZIERTE_IMAGE_ID"
```

Dieser Modus arbeitet ausschließlich mit lokalen Images. Die Vorabprüfung der Provenance ist Teil des Offline-Transfers. Zusätzliche Absicherung auf dem dedizierten Testserver: während des Imports die externe Netzverbindung der Test-VM trennen. Im Online-Modus werden Images und Anonymizer-Abhängigkeiten vor dem Start der importierten Dienste bereitgestellt.

Die Testkopie deaktiviert bestehende Inboxen, Webhooks und Automationsregeln. In SQLite werden Workflow-Aktivierungen, registrierte Webhooks und wartende Ausführungen stillgelegt. Community-Nodes bleiben auf dem Datenträger. n8n und Anonymizer erhalten ausschließlich Container-Loopback, die Anwendung und ihre DB-Dienste ein internes Netz. Netzwerke und Workflow-Aktivierung bis zum Ende der Testabnahme so belassen.

**Abbruch und Wiederanlauf:** Ein vollständig geprüfter Lauf hinterlässt restore-state/COMPLETE. Fehlt diese Datei, ist die Testinstanz nicht abgenommen. Bei behandelbaren Importfehlern stoppt das Skript das Compose-Projekt und erhält dessen Daten. Nach Hostausfall vor Diagnose sicherstellen, dass die Testinstanz weiterhin abgeschottet ist. Keine Dumps in teilweise befüllte Datenbanken erneut einspielen. Den fehlerhaften Zielstand für die Diagnose belassen und nach Korrektur des Exports oder der Voraussetzungen den gleichen Aufruf auf einem neuen leeren Testdaemon mit frischem Paketverzeichnis wiederholen. Auf dem dedizierten Testserver anschließend ein bekanntes synthetisches Ticket mit Upload prüfen, beide Rollensätze und Schema-Versionen vergleichen sowie n8n-Anmeldedaten anhand eines freigegebenen Offline-Testfalls auf Entschlüsselbarkeit prüfen.

Beim Restore zeigt die Konsole den Dienst und den aktuellen Arbeitsschritt. Für den pg-n8n-Import werden Client-Lesbarkeit des Custom-Archivs, PostgreSQL-Hauptversion 16 und Verfügbarkeit von vector und pgcrypto geprüft. Der Import braucht im DB-Container vorübergehend zusätzlichen freien Platz in Größe des komprimierten Dumps. Ein Fehler im transaktionalen pg_restore kann sämtliche zuvor in dieser Transaktion erzeugten Tabellen zurückrollen. Für den Abnahmebericht nur die ausgegebene Phase, Kategorie, Versionsnummern und den Exitcode erfassen. Bei unbekannter Kategorie bleibt die Detailursache offen.

Kann der Docker-containerd-Store die unabhängig bestätigte Image-ID nicht als Referenz auflösen, zusätzlich `--offline-image-ref <lokaler-tag>` angeben. Bei abweichender Inspect-ID prüft der Installer die SHA-256-Summe der exportierten Linux-amd64-Imagekonfiguration gegen `--offline-image-id`. Dies benötigt Docker mit `image save --platform` und temporären Speicher für das Image. Alle Dienstimages werden vor der ersten Kopie von Importdaten geprüft.

### PostgreSQL 16: Herkunft des Grantors beim Rollenimport

Der Initialbenutzer des Quellclusters ist die Rolle mit OID 10. Das Compose-Beispiel verwendet standardmäßig n8n als POSTGRES_USER. Der tatsächlich initialisierte Datenbestand kann einen anderen Bootstrap-Benutzer haben. Ein Rollenexport ohne OIDs belegt diese Herkunft für sich allein nicht. PostgreSQL 16 verlangt beim Wiederherstellen expliziter Grantors deren ADMIN-Option auf der gewährten Rolle, mit einer Ausnahme für den tatsächlichen Bootstrap-Benutzer.

Für betroffene Exporte beim autorisierten Exportieren den Namen aus dem **selben pg-n8n-Quellcluster** feststellen. Den Nachweis zusammen mit der exakten roles.sql im geschützten Export transportieren. Im Exportverzeichnis mit explizit gewählter libpq-Quellverbindung:

```bash
set -euo pipefail
umask 077
hash=$(sha256sum pg-n8n/roles.sql)
psql -XAt -v ON_ERROR_STOP=1 -v hash="${hash%% *}" > pg-n8n/bootstrap-role.json <<'SQL'
SELECT json_build_object('oid', oid::int, 'rolname', rolname, 'roles_sha256', :'hash')
FROM pg_catalog.pg_roles WHERE oid=10 AND rolsuper;
SQL
test -s pg-n8n/bootstrap-role.json
```

Der Restore prüft den Dateihash und den lokalen Sitzungsbenutzer gegen die Bootstrap-OID. Nur im abschließenden Mitgliedschaftsabschnitt eines kanonischen pg_dumpall-Rollenexports ersetzt er den nachgewiesenen ursprünglichen Bootstrap-Grantor durch pixeldesk_restore_admin. Rollen, Empfänger, Optionswerte, Reihenfolge und delegierte Grantors bleiben erhalten. Der transaktionale Import schreibt die Zuordnung mit Anzahl und Quellhash in state/bootstrap-grantor.json. Ohne Nachweis gilt der unveränderte Import. Bei einem Altexport die Herkunft über den zuständigen Exportbetreiber bestätigen lassen; den Namen nicht aus einer Fehlermeldung ableiten.
