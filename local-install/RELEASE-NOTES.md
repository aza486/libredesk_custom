# PixelDesk v2.9.0

PixelDesk liefert die Linux-amd64-Anwendung als geprüftes GHCR-Image aus. Der Release enthält die CycloneDX-Stückliste, den Trivy-Bericht, Build-Metadaten und die Referenz zur signierten Image-Provenance.

Das Installationspaket richtet die Anwendung, PostgreSQL, Redis, n8n, pgvector, den Anonymizer und das Learning-Schema auf einem frischen, isolierten Docker-Host ein. Externe Integrationen werden anschließend konfiguriert. Für Bestandsinstallationen vor dem Wechsel die Wiederherstellung auf einer separaten VM erproben.
