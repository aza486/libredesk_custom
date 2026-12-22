# Neuinstallation mit leeren Geschäftsdaten

PixelDesk erhält **eine vollständige Installation** aus Anwendung, PostgreSQL,
Redis, n8n, pgvector, Anonymizer sowie Learning- und Integrationsinfrastruktur.
Es gibt keine Basis-/Erweitert-Auswahl. Die folgenden Schritte beschreiben den
manuellen technischen Ablauf als Hintergrund. Der paketierte Fresh-/Restore-/
Upgrade-Installer und der geführte Migrationsaufruf sind in [INSTALL.md](INSTALL.md)
beschrieben; ihre Verfügbarkeit hängt vom freigegebenen Paketstand ab. Die Installation ist nach Schritt 1 noch
nicht vollständig. Bereitstellung aller Komponenten und Aktivierung einzelner
KI-Funktionen sind getrennt: Fehlende Providerzugänge dürfen keine erfundenen
Zugangsdaten oder unvollständigen Clientkonfigurationen erzeugen.

Nur auf einem **neuen isolierten Linux-Server bzw. eigenem Docker-Daemon**
ausführen. Die festen Container-/Netz-/Volumen-Namen und Hostports kollidieren mit
Raptor. Diese Anleitung wurde dort nicht ausgeführt. Keine historischen Daten,
Produktionsvolumes, Workflows, Schlüssel oder Zugangsdaten übernehmen.

## Voraussetzungen und Dateien

- Git, Docker Engine mit Compose v2, GNU make/Standardwerkzeuge, Go 1.27.4,
  Node 26.13.x und pnpm 12.18.0; Python 3 und PostgreSQL-Client `psql` für F15-01.
  Netzwerkzugriff auf Image-Registries, Go-/npm-/PyPI-Pakete und GitHub-Releases.
- Freigegebenen Quellstand einschließlich der Fresh-Install-Korrektur verwenden;
  lokale uncommittete Änderungen sind erst nach ihrer späteren Veröffentlichung
  Teil eines neuen Clones. Keine erfolgreiche Neuinstallation dieses Standes behauptet.
- Diese Anleitung, `local-install/n8n/` und `local-install/n8n-postgres/` sind im
  Repository getrackt und gehören zur vollständigen Installation.
  Nicht durch historische SQL-Dumps ersetzen.
- Ein privates Workflow-Repository ist nur für die gewünschten n8n-Funktionen
  separat bereitzustellen. Die Infrastruktur wird auch bei noch nicht
  konfigurierten Workflows oder externen APIs installiert. Die freigegebene
  Workflow-Verteilung ist eine offene Installer-Aufgabe; keine historischen
  Exporte mit Zugangsdaten übernehmen. Bestehende Backup-Verfahren bleiben unverändert.

## 1. Anwendung vorbereiten und bauen (technischer Teilschritt)

```sh
# Auf dem neuen Server: URL und freigegebenen Commit bewusst einsetzen.
git clone https://github.com/aza486/libredesk_custom.git /opt/libredesk-custom
cd /opt/libredesk-custom
git checkout <FREIGEGEBENER_COMMIT>
cp config.sample.toml config.toml
mkdir -p uploads
```

`config.toml` neu einrichten: eigener `app.encryption_key` mit genau 32 Zeichen,
DB `db:5432` und Redis `redis:6379`. Neue Root-`.env` mit `POSTGRES_USER`,
`POSTGRES_DB`, `POSTGRES_PASSWORD`, `LIBREDESK_SYSTEM_USER_PASSWORD` anlegen.
DB-Namen/Zugang in TOML und ENV müssen übereinstimmen. Das Systempasswort muss
die vorhandenen Stärkeanforderungen erfüllen. Secrets im geschützten Editor oder
vorhandenen Secret-Werkzeug setzen, nicht in diese Anleitung oder Shell-Historie.
`config.toml` und beide späteren `.env`-Dateien nur für den Betreiber lesbar halten.
`OPENAI_API_KEY`/`TRANSCRIPTION_PROVIDER` erst für verwendete PixelDesk-Funktionen
einrichten. Ohne E-Mail-Postfach soll der Anwendungsstart funktionieren;
der tatsächliche Empfang/Versand benötigt eingerichtete Postfächer und Transportzugänge.

```sh
make build
docker compose -p libredesk-custom -f docker-compose.yml config --quiet
docker compose -p libredesk-custom -f docker-compose.yml up -d --build
docker compose -p libredesk-custom -f docker-compose.yml ps
docker compose -p libredesk-custom -f docker-compose.yml exec -T app ./libredesk --check-system-tags --config /libredesk/config.toml
```

`make build` baut Main, Widget, Backend und bettet Schema/i18n/static ein.
Das bestehende Dockerfile benötigt dieses neue Linux-Binary für die Zielarchitektur.
Compose wartet auf PostgreSQL-Health und gestartetes Redis; App-Installation/
Upgrade laufen bereits im vorhandenen Startkommando. Bei fehlender Bereitschaft
erst Status prüfen, nicht blind erneut initialisieren. Öffentliche PixelDesk-URL
anschließend unter den bestehenden allgemeinen Einstellungen (`app.root_url`)
setzen. Für erste Funktionstests Postfächer/SMTP/IMAP erst nach Bedarf einrichten.

### Noch nicht konfigurierte KI-Clients innerhalb der vollständigen Installation

Der erste technische Schritt verwendet `docker-compose.yml`. Anschließend werden
auch n8n, pgvector und Anonymizer nach den folgenden Abschnitten bereitgestellt;
dies ist keine zweite Installationsvariante. Die Beispielkonfiguration lässt Feedback,
Style und Provenienz vollständig leer. Learning benötigt ohne Konfiguration
keine externe Datenbank; die leere Whisper-Konfiguration aktiviert keine
Transkription. Keine KI-Pins, Endpunkte oder Tokens nur teilweise setzen.
Der bisherige Fehler war ein von Compose erzwungener IP-Pin bei ansonsten leerer
Integration. Der Client muss diese Teilkonfiguration weiterhin ablehnen.

Die Root-Datei erzeugt weiterhin das bestehende Integrationsnetz mit unverändertem
Namen und Subnetz. Sie startet dadurch keine n8n-/Anonymizer-Dienste und fordert
keine externe KI-Datenbank an. Die Ressourcenidentität wird in diesem Paket nicht
umgebaut. `docker-compose.test.yml` bleibt eine separate, unveränderte
Testkonfiguration; das interne Pin-Fragment nicht damit kombinieren.

`cmd/init.go:initConfig` lädt zuerst die TOML-Dateien in ihrer Reihenfolge und
danach `LIBREDESK_`-Umgebungsvariablen. Eine **gesetzte leere** Variable überschreibt
somit einen TOML-Wert. Eine nicht vorhandene Variable tut das nicht.

`LIBREDESK_FORM_RECIPIENTS__DATABASE_DSN` steht in der Basisdatei deshalb als
wertloser YAML-Schlüssel, nicht als `${VARIABLE}` oder `${VARIABLE:-}`. Compose
reicht einen aufgelösten Wert durch und entfernt eine nicht auflösbare Variable
aus der Containerumgebung. Die Variable vollständig weglassen, wenn TOML gelten
soll; ein expliziter Eintrag mit leerem Wert deaktiviert dagegen die TOML-DSN.
Sie kann weiterhin aus der vorgesehenen Compose-Umgebung, etwa Shell oder `.env`,
bereitgestellt werden. Keine DSN in die versionierten YAML-Dateien eintragen.
Bei Bestandsinstallationen kann eine bislang durch eine leere ENV verdeckte
TOML-DSN dadurch wieder wirksam werden. Die Upgrade-Vorprüfung muss deshalb auch
ungewollte Aktivierungen erkennen.
Siehe [Compose-Umgebungsvariablen](https://docs.docker.com/reference/compose-file/container-spec/#environment).

Bei leerer Form-Recipient-DSN wird keine externe DB-Verbindung eröffnet.
Technische Senderklassifikation, Berechtigungen und die Pflicht zur manuellen
Empfängerentscheidung bleiben erhalten; die Änderung schafft keinen
unsicheren Ersatzempfänger. Eine gesetzte DSN wird weiterhin unverändert als
separate, lazy geöffnete Verbindung behandelt.

### Interne Konfigurationsstruktur und Aktivierung von KI-Clients

Alle Komponenten gehören zur Installation. Einzelne KI-Clients werden erst mit
ihrer jeweils vollständigen TOML-Sektion konfiguriert (`ai_feedback`, `ai_style` oder
`ai_provenance`). HTTPS benötigt Endpunkt und Token sowie leere interne
HTTP-Ausnahmefelder. Internes HTTP benötigt zusätzlich denselben exakten
`internal_http_endpoint` und genau eine gültige private `internal_http_ip`.
Noch nicht konfigurierte Sektionen bleiben vollständig leer. Schlüssel und Variablennamen
ändern sich nicht. Weitere Umgebungsüberschreibungen sind bei Bedarf über eine
eigene ausdrücklich ausgewählte Compose-Datei mit den bestehenden Namen möglich.

`docker-compose.integrations.yml` bleibt ein **internes Konfigurationsfragment**
für die bisherigen vollständig konfigurierten internen HTTP-Webhooks. Es ist
keine Produktvariante und keine Datei zur Bereitstellung von n8n oder Anonymizer.
Sie setzt nur diese
vier bisherigen Pins, ohne Endpunkte, Tokens oder Datenbankzugänge zu enthalten:

| Einstellung | Bisheriger Wert |
| --- | --- |
| `ai_feedback.internal_http_ip` | `172.30.240.5` |
| `ai_style.internal_http_ip` | `172.30.240.5` |
| `ai_provenance.internal_http_ip` | `172.30.240.5` |
| `ai_learning.anonymizer_internal_http_ip` | `172.30.240.7` |

Der letzte Wert ist derzeit ein ignorierter Legacy-Schlüssel der nativen
Learning-Prüfung/-Veröffentlichung. Er wird für die Bestandskonfiguration erhalten;
er aktiviert keine Learning-Datenbank. Deren DSN und die Form-Recipient-DSN sind
voneinander und von den drei Webhooks unabhängig.

Die Zusatzdatei ist keine automatisch geladene Override-Datei. Sie wird nur per
`-f` oder bewusst gesetztem `COMPOSE_FILE` ausgewählt. Sie aktiviert alle drei
HTTP-Pins gleichzeitig und setzt deshalb vollständige zugehörige TOML-Einstellungen
voraus. Der spätere Installer muss dies vor der Auswahl prüfen. Bei noch
unkonfigurierten Clients bleibt dieses Fragment unbenutzt, während alle Dienste
dennoch installiert werden. Auch HTTPS-Clients dürfen keine internen HTTP-Pins
erhalten. Fehlen erforderliche Angaben, bleibt die Ablehnung der ungültigen
Sicherheitskonfiguration erhalten. Den geprüften Dateisatz für spätere Compose-Aufrufe
beibehalten. Beispiel nur zur späteren Syntaxprüfung auf dem freigegebenen Ziel:

```sh
docker compose -p '<BISHERIGER_PROJEKTNAME>' \
  -f docker-compose.yml -f docker-compose.integrations.yml config --quiet
```

Kein expandiertes `docker compose config` mit Zugangsdaten veröffentlichen.
Dateireihenfolge und Umgebungs-Merge folgen dem
[Compose-Merge-Vertrag](https://docs.docker.com/compose/how-tos/multiple-compose-files/merge/).
Es werden keine SSRF-, Redirect-, Authentifizierungs- oder Endpunktprüfungen geändert.

## 2. n8n, pgvector und Anonymizer bereitstellen

Den neuen Installationsbestand nach `local-install/n8n/` legen, dann:

```sh
cd /opt/libredesk-custom/local-install/n8n
cp .env.example .env
chmod 600 .env
```

`N8N_POSTGRES_PASSWORD` und `N8N_ENCRYPTION_KEY` mit **neuen unabhängigen Secrets**
füllen; leere Werte verhindern die Compose-Auflösung. Die Datenbankvariablen
betreffen pg-n8n, nicht die PixelDesk-Datenbank. Der initiale DB-Owner ist kein
späteres Workflow-Laufzeitcredential. `N8N_HOST`, `WEBHOOK_URL`, Protokoll und
Cookie-/Proxy-Einstellungen an den Testserver anpassen. Die Beispiele verwenden
direktes HTTP; bei vorgeschaltetem TLS-Proxy URL und Secure-Cookie entsprechend
setzen. Der Encryption-Key bleibt für dieses neue n8n-Volume stabil.

Die Compose-Datei benötigt eine freigegebene **öffentliche CA-Zertifikatsdatei in
PEM-Format**, standardmäßig `certs/picturesoftRoot.crt` neben dem Compose.
Diese Datei wird absichtlich nicht mitgeliefert. Für den Zielserver passende CA
von der zuständigen Stelle beziehen und Identität/Gültigkeit prüfen; keine
privaten Schlüssel und kein ungeprüftes Produktionszertifikat kopieren.
Alternativen Pfad über `N8N_CA_FILE` setzen. Der schreibgeschützte Mount verweigert
das automatische Anlegen eines Verzeichnisses bei fehlender Quelldatei.

```sh
# Nur auf dem neuen Ziel: vorhandene Namen dürfen keine fremden Daten enthalten.
docker network inspect libredesk-custom_libredesk libredesk_integrations
docker volume ls
# Erst wenn beide Namen noch nicht existieren:
docker volume create n8n_new
docker volume create pg_data
docker compose -p n8n config --quiet
docker compose -p n8n up -d --build
docker compose -p n8n ps
```

`volume create` leert vorhandene Volumes **nicht**; deshalb vorher Namen prüfen.
PixelDesk muss zuerst die zwei extern referenzierten Netze erzeugen. Projektnamen
**`libredesk-custom`** und **`n8n`** beibehalten; der neue Compose setzt zusätzlich
`name: n8n`, damit der Unterordner keine abweichende Netzidentität verursacht.
n8n erzeugt `n8n_n8n_network` selbst. Kein manuelles Netzwerk-Anhängen nötig.
`libredesk_integrations` benötigt das freie Subnetz `172.30.240.0/24`:
n8n `172.30.240.5`, Anonymizer `172.30.240.7`. Dazu passen die Pins der ausdrücklich
ausgewählten `docker-compose.integrations.yml`; die Basisdatei setzt sie nicht.
Bei anderem Subnetz alle Netz-/Pin-Werte gemeinsam bewerten.

Images: n8n **2.25.7**, vorhandenes PG16-/pgvector-0.8.6-Image mit gleichem Digest,
Anonymizer Python 3.12. Dessen Implementierung ist bytegleich übernommen;
FastAPI 0.139.2, Uvicorn 0.51.0, spaCy 3.8.14 und Modell 3.8.0 sind festgelegt.
Das Modell wird als festes Wheel mit SHA-256 aus dem
[offiziellen spaCy-Modellrelease](https://github.com/explosion/spacy-models/releases/tag/de_core_news_lg-3.8.0)
installiert; Build prüft Paketkonsistenz und tatsächliches Laden des Modells.
Basisimage und transitive Python-Abhängigkeiten sind damit noch kein vollständiger
Digest-/Hash-Lock. Ein realer Neubuild ist Teil des folgenden isolierten Tests.

## 3. Leeres Workflow-Schema installieren

n8n erzeugt im neuen `n8n_new`-Volume seine eigene SQLite-Instanz und benötigt ein
neues Owner-Konto. **pg-n8n enthält die Workflow-/Learning-Daten, nicht die
n8n-Credentials.** PostgreSQL-Bereitschaft abwarten; dieses Compose hat dafür
keine projektübergreifende Startabhängigkeit.

Den unveränderten getrackten F15-01-Bestand verwenden. Explizite libpq-Verbindung
auf die **neue** pg-n8n-DB einstellen (`PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
geschützte Passwortbereitstellung). Vom Testhost ist der Port **5434**, intern
`pg-n8n:5432`. Neues Extension-Installationskonto und getrennten vertrauenswürdigen
Schema-Owner einrichten; nicht gegen PixelDesk oder eine Produktions-DB ausführen.

```sh
cd /opt/libredesk-custom/local-install/n8n-postgres
# Mit Extension-Installationskonto und explizit gewählter neuer Ziel-DB:
psql -X -v ON_ERROR_STOP=1 -f sql/000_extensions.sql
# Jetzt libpq-Verbindung auf den getrennten Schema-Owner umstellen:
python3 install.py
python3 install.py --check
# Separate eingeschränkte Principals vorher administrativ anlegen:
# n8n_workflow, libredesk_learning, n8n_case_publisher, n8n_vector
python3 configure_roles.py --workflow-role n8n_workflow \
  --case-publisher-role n8n_case_publisher --vector-role n8n_vector
```

Rollenpasswörter, LOGIN/CONNECT und `pg_hba` sind bewusste neue Einrichtung;
der getrennte Schema-Owner benötigt CREATE im Ziel-Schema `public`.
Der Rechtehelfer erstellt keine Zugangsdaten. Das Vector-Profil ist für die
bestehenden nativen PGVector-Nodes nötig und bleibt vom allgemeinen Workflow-
Credential getrennt; Review/Publisher ebenfalls getrennt. Keine produktiven
Rollen/IDs übernehmen. Optionales Knowledge-Modul für den ersten Test weglassen.
Den versionierten Schema-/Rechtevertrag beschreiben
[`n8n-postgres/manifest.json`](n8n-postgres/manifest.json),
[`n8n-postgres/install.py`](n8n-postgres/install.py) und
[`n8n-postgres/configure_roles.py`](n8n-postgres/configure_roles.py).

## 4. Workflows und neue Integrationszugänge

Bestehendes privates Workflow-Repository auf dem neuen Server klonen. Gewünschte
JSONs über den vorhandenen n8n-Import zunächst **inaktiv** importieren und Zustand
kontrollieren. Keine Aktivierungszustände, alte Pin-Daten oder Ausführungszustände
blind übernehmen; historische Alternativflows nicht parallel einschalten.
Bestehende Exporte werden hier nicht verändert. Alte Credential-IDs ersetzen
keine neuen Zugangsdaten oder Projekt-/Owner-Zuordnungen.

- PostgreSQL-Credentials auf neue Rollen/DBs zuordnen: Workflow, Vector und
  PixelDesk-Registry-Lesen separat; PixelDesk-Learning-/Publisher-DSNs gemäß Vertrag.
- Neuen aktiven PixelDesk-Integrationsagenten mit beliebiger ID und API-Key/Secret
  erstellen. Nur benötigte Ticket-/Inbox-Rechte und `messages:read`, `messages:write`,
  `conversations:update_tags`, `conversations:add_system_tags`, ggf. Status/
  Priorität und `messages:write_spam_detection_note` vergeben. Neue ID separat in
  `ai_analysis.allowed_agent_ids` eintragen; ID 41 ist keine Voraussetzung.
- Neue OpenAI- und externe Bestell-/Produktsuch-Credentials zuordnen; LAN-Ziele
  und passende CA prüfen. Eingangs-, Feedback-, Style- und Versandabschluss-
  Webhooks samt notwendigen Sender-/Empfänger-Secrets bewusst einrichten;
  PixelDesk-Abonnements nicht aus Datenbankkopien ableiten.
- Vor Funktionsaktivierung bekannte F15-Vertragslücken berücksichtigen:
  Spam-Notizzweck/-Erfolgskette und kontaktlose interne Tickets. Eingangsauthentisierung
  bleibt die gesonderte F15-02-Abnahme; dieser Bestand implementiert sie nicht.

## 5. Erreichbarkeit und Abnahme

Der gewünschte Weiterbetrieb des Kerns bei KI-Ausfällen ist noch nicht vollständig
erreicht: Eine konfigurierte, beim Start unerreichbare Learning-Datenbank führt in
`cmd/learning.go` zum Prozessabbruch; beim aktivierten Case-Publisher gilt dies
auch für dessen DB. Das ist eine offene Anwendungskorrektur, kein Anlass,
Zugangsdaten, IP-Pins oder Sicherheitsprüfungen zu entfernen. Noch nicht
konfigurierte Learning-Clients eröffnen dagegen keine Verbindung. Infrastruktur
installieren bedeutet deshalb nicht, eine unvollständige DSN oder Clientsektion zu setzen.

OpenAI- und n8n-Clientkonstruktoren prüfen Konfiguration, nicht Erreichbarkeit.
Anfragefehler werden in den untersuchten KI-Pfaden zurückgegeben; Hintergrund-
Feedback/Provenienz wird separat erneut versucht. Die native Learning-Prüfung
benötigt keinen laufenden Anonymizer. Der manuelle Versand behält seine bestehenden
Empfängerbestätigungen bei; eine ausgefallene Form-DB darf keinen unsicheren
Ersatzempfänger liefern. Das sind Sourcecode-Befunde, keine praktische Ausfallabnahme.

Zuerst `docker compose ... ps` und DB-/App-Bereitschaft prüfen. Auf dem neuen Ziel
DNS/TCP aus dem jeweiligen Container und anschließend fachliche HTTP-Tests mit
synthetischen Daten durchführen:

| Verbraucher | Interne Ziele |
|---|---|
| PixelDesk | `db:5432`, `redis:6379`, `n8n:5678` |
| n8n | `pg-n8n:5432`, `libredesk_db:5432`, `libredesk_app:9000`, `anonymizer:8001/analyze` |

Hostports bleiben wie im Bestand: PixelDesk 9000, n8n 5678, pg-n8n 5434,
Anonymizer 8001; PixelDesk-DB/Redis nur Host-Loopback 5432/6379.
Proxy-/Basis-URLs und freie Ports für den Testserver passend konfigurieren.
Kein Zugriff auf produktive Endpunkte, keine echten Kundenmails.

Abnehmen: leerer PixelDesk-Start/Systemdatenprüfung, F15-01-Schema-Check,
Anonymizer mit synthetischem Text, neue Credentials, ein ausgewählter Eingang/
Analyse-Pfad sowie Feedback/Versandabschluss bei Bedarf. Erst nach diesen Tests
gewünschte Workflows bewusst aktivieren. Historische Datenübernahme, neue
Backup-Systeme, PDF-Service und Bewerbungsgenerator gehören nicht hierzu.

## 6. Späteres Upgrade bestehender Installationen

**Die neue Basisdatei allein ist kein kompatibles Produktionsupgrade für den
bisherigen vollständigen Integrationsbetrieb.** Die bisherigen vier Pins kamen
aus Compose und konnten TOML-Werte übersteuern. Die vorhandene Installation muss
beim später freigegebenen Upgrade entweder den Dateisatz aus Basis und
`docker-compose.integrations.yml` beibehalten oder nachweislich gleichwertige
effektive Pins über eine bewusst geprüfte andere Konfiguration erhalten.

Den tatsächlich bisherigen Compose-Projektnamen und das Projektverzeichnis
übernehmen, nicht vom neuen Checkout-Verzeichnis ableiten. Im hier dokumentierten
Layout heißt das Projekt `libredesk-custom`; eine reale Installation muss das
gesondert bestätigen. Container, Netzwerke, Subnetze, Upload-Mounts, Volumes,
DB-Namen/-Rollen, Secrets und TOML-Vertrag bleiben bestehen. Die Zusatzdatei
definiert keine dieser Ressourcen neu. Keine Netzwerke oder Volumes neu anlegen,
um einen ungeklärten Identitätsunterschied zu umgehen.

### Vorgesehene Installer-/Upgrade-Vorprüfung (noch nicht implementiert)

1. Nach späterer Freigabe den bisherigen und geplanten Dateisatz, Projektnamen,
   Projektpfad, Umgebungsquellen und TOML-Dateien ausdrücklich bestimmen.
2. Beide effektiven Konfigurationen in einem geschützten Prozess vergleichen,
   einschließlich TOML-/ENV-Vorrang und Unterscheidung fehlend/leer. Keine
   expandierten Konfigurationen oder Secretwerte in Logs/CI-Artefakten ablegen.
3. Für bisher konfigurierte Integrationen Endpunkt, exakte HTTP-Freigabe,
   effektive IP und Authentifizierung erhalten und mit den bestehenden
   Konstruktorregeln validieren. Auch den bisherigen Legacy-Pin erhalten.
   Form-Recipient-/Learning-DSNs unabhängig auf ungewollten Verlust prüfen.
4. Bei Verlust, ungewollter Änderung/Aktivierung, Teilkonfiguration, fehlenden Dateien oder
   nicht eindeutigem Vergleich **vor jeder Änderung abbrechen**. Nur betroffene
   Feldnamen und technische Fehlerkategorien melden. Bewusste Deaktivierungen
   benötigen eine gesondert dokumentierte Entscheidung.
5. Ressourcenidentitäten und gemountete Pfade vergleichen; abweichende Projekte,
   Volumes, Datenbankziele/-rollen oder Netzzuordnungen ebenfalls blockieren.
6. Erst nach geprüfter Sicherung, isoliertem Restore-/Upgrade-Test und gesonderter
   Produktionsfreigabe fortfahren. Dieses Arbeitspaket führt keine Migration aus.

### Regressionstests und noch erforderliche Abnahme

`cmd/optional_integrations_config_test.go` verwendet synthetische TOML-Dateien,
isolierte Prozessvariablen und die tatsächlichen Konfigurations-/Clientfunktionen.
Es startet keine Anwendung, führt keine HTTP-Anfrage und keinen DB-Ping aus.
Abgedeckt sind Beispieldefaults einschließlich Transkription, alle acht
Kombinationen der drei Webhooks, Teilkonfigurationen, IP-Prüfung, TOML-/ENV-Vorrang,
Legacy-Anonymizer und eine fehlende beziehungsweise unabhängig gesetzte Form-DB.

Die statischen Python-Tests unter `tests/test_compose_integrations.py` benötigen
Python >= 3.11 und PyYAML. Sie laden nur getrackte YAML-/TOML-Quellen, keine `.env`,
führen kein Docker aus und prüfen Basis-/Testdatei, Zusatzdatei und Netz-/Pin-Verträge.
Sie ersetzen keine echte Compose-Interpolation oder Zusammenführung.

Spätere CI-Befehle, keine Anwendungs-/Go-Testausführung dieses Pakets auf Raptor:

```sh
go test ./cmd -run '^TestOptional(Integration|FormRecipient)' -count=1
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s local-install/tests -p 'test_compose_integrations.py'
```

Auf einem isolierten Testziel zusätzlich abnehmen: die vollständige Installation mit noch nicht konfigurierten KI-Clients und danach
gezielt gestoppte ergänzende Dienste (keine weitere Produktvariante),
jede einzelne Clientaktivierung und vollständige HTTP-Konfiguration mit synthetischen
lokalen Empfängern, abgelehnte Teilkonfigurationen, tatsächliche Compose-Durchreichung
bei fehlender/leer gesetzter DSN und TOML-only-DSN sowie Upgrade und Restore mit
erhaltenen Ressourcen. Ein absichtlich fehlender Zusatzdateisatz muss die künftige
Vorprüfung stoppen. Go-Tests und diese praktischen Szenarien sind noch auszuführen.
