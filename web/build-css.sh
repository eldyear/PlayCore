#!/bin/sh
# Пересобрать web/app.css после изменения классов в templates/index.html (нужен Node.js).
cd "$(dirname "$0")/.." || exit 1
npx --yes tailwindcss@3.4.17 -c web/tailwind.config.js -i web/input.css -o web/app.css --minify
