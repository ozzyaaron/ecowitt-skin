# Ecowitt Dashboard

A clean, fast replacement dashboard for viewing Ecowitt weather station data. Single Go binary, no build tools required.

## Quick Start

```bash
go build -o ecowitt-dashboard .
ECOWITT_DEVICE_ID=158608 ./ecowitt-dashboard
```

Open http://127.0.0.1:8080 and sign in with your ecowitt.net credentials.

## Configuration

All configuration is via environment variables:

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `ECOWITT_DEVICE_ID` | Yes | — | Your device ID (visible in the ecowitt.net URL) |
| `ECOWITT_EMAIL` | No | — | Auto-login on startup |
| `ECOWITT_PASSWORD` | No | — | Auto-login on startup |
| `LISTEN_ADDR` | No | `127.0.0.1:8080` | Address to listen on |

### Finding your device ID

Go to https://www.ecowitt.net, log in, click on your device. The URL will be something like:

```
https://www.ecowitt.net/home/index?id=158608
```

The number after `id=` is your device ID.

### Auto-login

If you provide `ECOWITT_EMAIL` and `ECOWITT_PASSWORD`, the server logs in automatically on startup. Otherwise you'll see a login form in the browser.

```bash
ECOWITT_DEVICE_ID=158608 \
ECOWITT_EMAIL=you@example.com \
ECOWITT_PASSWORD=yourpass \
./ecowitt-dashboard
```

## Features

- Real-time sensor cards (temperature, humidity, soil moisture, pressure, battery)
- Time-series charts (1h, 24h, 7d, 30d)
- Sidebar navigation to jump between charts
- Auto-refresh every 60 seconds (cards only — charts don't flicker)
- Responsive: 4-column grid on desktop, stacked on mobile

## Architecture

```
Go binary (~9MB)
├── Proxy: forwards 4 endpoints to ecowitt.net
│   /api/home    → current sensor readings
│   /api/data    → chart time-series
│   /api/device  → device metadata
│   /api/devices → attached sensors
└── Static: serves embedded HTML + JS frontend
```

No database, no npm, no build step. The frontend is plain HTML + vanilla JS with Tailwind (CDN) and uPlot (CDN) for charts.

## Development

```bash
# Run tests
go test -v ./...

# Build
go build -o ecowitt-dashboard .

# Run
ECOWITT_DEVICE_ID=158608 ./ecowitt-dashboard
```

Edit files in `dist/` (the frontend) and rebuild the Go binary to pick up changes.
