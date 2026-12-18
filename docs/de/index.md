---
title: static-server
description: Ein kleiner, gehärteter Server für statische Websites und Single-Page-Apps, gebaut als Basis-Image für deine Website-Images.
icon: lucide:server
---

static-server liefert die Dateien einer Website aus einem Container aus. Er läuft auf `scratch` als Nutzer ohne Root-Rechte, braucht kein beschreibbares Dateisystem und stellt keine ausgehenden Verbindungen her.

Du baust eine Website einmal. Beim Start schreibt der Server deine Adressen, deinen Basispfad und deine Links in die Dateien. So läuft ein Image auf einem eigenen Host oder unter einem Pfad. Mehr dazu steht unter [Was static-server ist](/getting-started/what-is-static-server).
