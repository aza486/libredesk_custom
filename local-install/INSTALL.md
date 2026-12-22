# PixelDesk v2.9.0 auf Linux amd64

Auf einer frischen dedizierten VM mit lokalem Docker Engine, Compose v2+, Bash, Python 3, psql, OpenSSL, curl, flock und aktueller authentifizierter GitHub CLI installieren. Für das Anonymizer-Image werden Python-Pakete und das Sprachmodell heruntergeladen. Alle Dienstports sind an Loopback gebunden. TLS-Reverse-Proxy und Firewall vor öffentlicher Nutzung selbst konfigurieren.

Die Release-Dateien aus dem offiziellen GitHub-Release beziehen. Im Downloadverzeichnis zuerst `sha256sum -c SHA256SUMS` ausführen. Diese Dateiprüfsummen sind unsigniert. Das Installationsskript prüft die GitHub-Image-Attestation gegen Digest und Quellcommit. Das Paket in ein dauerhaftes, nur dem Betreiber zugängliches Verzeichnis entpacken. In `pixeldesk/n8n/certs/custom.crt` das ausdrücklich freigegebene öffentliche CA-Zertifikat bereitstellen. Aus einer sauberen Shell ohne geerbte Anwendungs-, Compose- oder libpq-Konfiguration `./install.sh` ausführen. Das Skript benötigt Zugriff auf den lokalen Docker-Socket. Das private Verzeichnis state enthält die generierten Zugangsdaten einschließlich des initialen Systempassworts. Zugriff auf den Betreiber beschränken.

Unter localhost:9000 anmelden und den n8n-Owner über Loopback an Port 5678 einrichten. Private Workflow-Definitionen separat prüfen und ohne historische Zugangsdaten importieren. Neue eingeschränkte Principals aus state/roles.env entsprechend ihren Rollen zuordnen. SMTP, Learning-Clients, Webhooks und externe Provider erst nach vollständiger Konfiguration aktivieren. Vor einem erneuten Lauf dieselbe Installation und denselben Daemon verwenden.

## Backup, Update und Rollback

In einem Wartungsfenster Schreibzugriffe sperren und Anwendung, Worker und n8n anhalten. Beide PostgreSQL-Datenbanken samt Rollen sichern, konsistente Snapshots der Volumes einschließlich Redis und n8n-SQLite erstellen. Uploads, Konfiguration, CA, private Schlüssel und sämtliche state-Dateien verschlüsselt sichern. Aktuellen Digest, Compose-Projektnamen, Netzwerke, Images und Release-Paket protokollieren. Restore auf isolierter VM testen. Für ein Update zuerst einen Klon mit wiederhergestellten Daten und bisherigen Schlüsseln gegen das neue Release testen. Freigabe und Umschaltung manuell durchführen. Bei Schemaänderungen für den Rollback Daten, Images und Konfiguration gemeinsam auf den gesicherten Stand zurückbringen. Das Fresh-Install-Skript ist für Wiederholungen derselben Version vorgesehen.

## Abnahme auf der Test-VM

1. Unveränderten VM-Snapshot erstellen. Falsche Prüfsumme, fehlende CA, veränderten Digest und vorhandene gleichnamige Ressourcen einzeln testen. Jeder Fall muss vor Dienststart abbrechen.
2. Installation mit neuen Daten durchführen. Alle sechs Container prüfen. PixelDesk-Login, Systemtags, Redis, pgvector, Schema-Prüfung, n8n-Readiness und Anonymizer mit synthetischen Daten testen.
3. Ohne externe Zugangsdaten ein Testticket mit Upload anlegen. Getrennte Learning-/Publisher-Rechte prüfen. Privaten Testworkflow nur mit expliziter Freigabe aktivieren.
4. Installer erneut ausführen und VM neu starten. Schlüsselfingerprints, Daten, Upload, System-Login und Netzwerkzuordnung vergleichen.
5. Backup auf zweiter leerer VM vollständig wiederherstellen und Rollback einschließlich Postgres-Rollen und n8n-Schlüssel nachweisen. Laufzeiten, Digests und Ergebnisse ohne Secrets protokollieren.
