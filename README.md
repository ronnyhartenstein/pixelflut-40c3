# Pixelflut-Client

    docker compose up --build

Dann http://localhost:8080 öffnen. Der Server lässt sich in der Oberfläche wählen oder eintippen. Startwert ist
`pxl.z-labor.space:1234`, anders mit `PIXELFLUT=host:port`.

## Nativ auf dem Mac (ohne Docker-Proxy)

Docker Desktop puffert ausgehende Daten. Ein natives Binary umgeht das;
gebaut wird es trotzdem in Docker (Intel-Mac: `GOARCH=amd64`):

    docker run --rm -v "$PWD":/src -w /src -e GOOS=darwin -e GOARCH=arm64 -e CGO_ENABLED=0 golang:1.25-alpine go build -o bin/pixelflut .
    docker compose down && ./bin/pixelflut

## Funktionen

- Bild (Datei, Drag & Drop, ⌘V), animiertes GIF oder Text
- 1–64 Verbindungen Upload-Limit (Standard 1 Mbit/s) und Puffergröße, live änderbar
- Größe, Drehen, Spiegeln, Kacheln, Vollbild
- Verschieben per Maus oder Pfeiltasten, Bewegungseffekte (nutzt `OFFSET`)
- Mehrere Mal-Reihenfolgen, wahlweise mit gemeinsamer Front aller Verbindungen
- Senderate, Pixel/s, Verlaufsgraph
- Wand ansehen und als PNG speichern (Viertelauflösung)

## Entwickeln

Lokaler Testserver (breakwater):

    PIXELFLUT=breakwater:1234 docker compose --profile test up --build

Tests: `docker run --rm -v "$PWD":/src -w /src golang:1.25-alpine go test ./...`
