---
title: static-server
description: Ein kleiner, gehärteter Server für statische Seiten und Single-Page-Apps, gebaut als Basis-Image für deine Seiten-Images.
icon: lucide:server
---

static-server liefert die Dateien einer Seite aus einem Container aus. Er läuft von `scratch` als Nutzer ohne Root-Rechte, braucht kein beschreibbares Dateisystem und ruft keinen anderen Server auf.

Du baust eine Seite einmal. Beim Start schreibt der Server deine Adressen, deinen Basispfad und deine Links in die Dateien. So läuft ein Image auf einem eigenen Host oder unter einem Pfad. Mehr dazu steht unter [Was static-server ist](/getting-started/what-is-static-server).
