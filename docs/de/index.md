---
title: static-server
description: Ein kleiner, gehärteter Server für statische Websites und Single-Page-Apps. Er ist das Basis-Image für die Images deiner Websites.
icon: lucide:server
---

static-server liefert die Dateien einer Website aus einem Container aus. Er läuft auf `scratch` als Nutzer ohne Root-Rechte, braucht kein beschreibbares Dateisystem und baut keine ausgehenden Verbindungen auf.

Deine Website baust du nur einmal, weil der Server beim Start deine Adressen, deinen Basispfad und deine Links in die Dateien schreibt. So kann dasselbe Image auf einem eigenen Host oder unter einem Pfad laufen. Mehr dazu steht unter [Was ist static-server](/getting-started/what-is-static-server).
