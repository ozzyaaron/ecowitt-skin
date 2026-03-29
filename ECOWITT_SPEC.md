# Ecowitt Dashboard — Implementation Spec

## Goal

A replacement web dashboard for viewing Ecowitt weather/sensor data. Read-only reskin — all device management, alerts, sharing, and settings remain on ecowitt.net. We consume their existing API.

---

## Scope

### In Scope
- **Dashboard**: Real-time sensor cards with current values, daily min/max, trends
- **Charts**: Historical time-series data with configurable date ranges
- **Device selector**: Switch between gateways (if multiple)
- **Data export**: CSV download of chart data

### Out of Scope (managed on ecowitt.net)
- Camera
- Weather Map
- Alerts
- Settings / Units
- Share management
- Device add/edit/delete
- User auth management

---

## Ecowitt API (consumed as-is)

All requests go to `https://www.ecowitt.net`. The app must proxy these to avoid CORS issues.

### Authentication

Two auth patterns coexist:

1. **Session cookie** — Used by legacy POST endpoints. The user logs in on ecowitt.net; we need to store/forward their session cookie.
2. **Signed query params** — Used by GET endpoints: `user_id={uid}&time={unix_ts}&sign={MD5_hash}`. The sign is an MD5 of the params + a user-specific application key.

**Practical approach**: Use the [Ecowitt public API](https://doc.ecowitt.net/) with an application key + API key, OR proxy the session-based endpoints through our backend. The application key approach is cleaner — it uses `api.ecowitt.net` and doesn't require session management.

### Endpoints We Use

#### Dashboard Data

**`POST /index/home`** — Current sensor readings for all panels.
- Request: `device_id={id}` (form-encoded)
- Returns all sensor groups with current values, daily min/max, units, timestamps
- Response shape:
```
{
  "errcode": "0",
  "data": {
    "tempin": {
      "title_custom": "Indoor",
      "title": "Indoor",
      "data": {
        "tempinf":          { "value": "66.9", "unit": "℉", "time": "Today 08:44" },
        "tempinf_increment": { "symbol": 1, "value": "0.5", "unit": "℉/hr" },
        "max_daily_tempinf": { "value": "67.1", "time": "Today 06:33" },
        "min_daily_tempinf": { "value": "64.8", "time": "Today 05:14" },
        "humidityin":       { "value": "38", "unit": "%" },
        "drew_tempin":      { "value": "40.0", "unit": "℉" },
        "sendible_tempin":  { "value": "66.9", "unit": "℉" }
      }
    },
    "ch_soil_temp_humidity{1-5}": {
      "title_custom": "Soil CH1",
      "title": "Grassroots",
      "data": {
        "soilmoisture{N}":          { "value": "37", "unit": "%" },
        "max_daily_soilmoisture{N}": { "value": "38" },
        "min_daily_soilmoisture{N}": { "value": "37" },
        "soilad{N}":                { "value": "210" }
      }
    },
    "pressure": {
      "data": {
        "baromrelin":  { "value": "25.05", "unit": "inHg" },
        "baromabsin":  { "value": "25.05", "unit": "inHg" }
      }
    },
    "batt": {
      "data": {
        "soilbatt1": { "value": "1.3", "unit": "V" },
        ...
      }
    }
  }
}
```

**`POST /index/get_data`** — Time-series chart data.
- Request: `device_id={id}` + date range params (`sdate`, `edate`, `time_meter`)
- Returns arrays of values per sensor, ~290 points per 24h (~5 min intervals)
- Response shape:
```
{
  "tempinf": {
    "title": "Indoor",
    "title_arr": ["Temperature", "Feels Like", "Dew Point"],
    "units": "℉",
    "list": {
      "tempinf":         ["66.0", "66.0", ...],
      "sendible_tempin": ["66.0", ...],
      "drew_tempin":     ["40.4", ...]
    }
  },
  "ch_soil_temp_humidity4": {
    "title": "EB1",
    "title_arr": ["Soil Moisture", "AD"],
    "list": {
      "soilmoisture4": [...],
      "soilad4": [...]
    }
  },
  ...
}
```

**`POST /index/get_device_info`** — Device metadata.
- Request: `device_id={id}`
- Returns: name, model, firmware version, lat/lon, timezone, RF frequency

**`POST /index/get_devices`** — List sensors attached to gateway.
- Returns: `device_list` array, sunrise/sunset data

#### Device List

**`GET /api/web/v1/device/getDeviceList`** — All devices for the user.
- Signed params: `user_id`, `time`, `sign`
- Used for the device selector dropdown

---

## Sensor Types (this device)

| Panel Key | Display Name | Metrics |
|-----------|-------------|---------|
| `tempin` | Indoor | Temperature, Humidity, Feels Like, Dew Point, rate of change |
| `ch_soil_temp_humidity1` | Grassroots | Soil Moisture %, AD value |
| `ch_soil_temp_humidity2` | EB2 | Soil Moisture %, AD value |
| `ch_soil_temp_humidity3` | EB3 | Soil Moisture %, AD value |
| `ch_soil_temp_humidity4` | EB1 | Soil Moisture %, AD value |
| `ch_soil_temp_humidity5` | GrassrootsDeep | Soil Moisture %, AD value |
| `pressure` | Pressure | Relative, Absolute (inHg), rate of change |
| `batt` | Battery | Per-sensor voltage, overall status |

The API returns whatever sensors are connected — the UI should render cards dynamically from the response keys, not hardcode the sensor list.

---

## UI Structure

### Layout
```
┌──────────────────────────────────────────────────┐
│  Device Selector          Last Report: Xs ago    │
├──────────────────────────────────────────────────┤
│ ┌──────┐ ┌──────┐ ┌──────┐ ┌──────┐             │
│ │Indoor│ │ EB1  │ │ EB2  │ │ EB3  │  ...        │
│ │      │ │      │ │      │ │      │             │
│ └──────┘ └──────┘ └──────┘ └──────┘             │
│ ┌──────┐ ┌──────┐ ┌──────┐ ┌──────┐             │
│ │Grass │ │Deep  │ │Press │ │Batt  │             │
│ └──────┘ └──────┘ └──────┘ └──────┘             │
├──────────────────────────────────────────────────┤
│ [24h ▾]  [◀ Mar/28/2026 ▶]            [Export]  │
│                                                  │
│  ──── Indoor Chart ────                          │
│  ──── EB1 Chart ────                             │
│  ──── EB2 Chart ────                             │
│  ...                                             │
└──────────────────────────────────────────────────┘
```

### Sensor Cards
Each card shows:
- **Title** (use `title_custom` if set, else `title`)
- **Primary value** — large, prominent (e.g., `66.9 °F`)
- **Secondary values** — smaller (humidity, dew point, AD value depending on sensor type)
- **Daily min/max** with timestamps
- **Trend indicator** — arrow up/down + rate of change (where available)

### Charts
- One chart per sensor group, stacked vertically
- Line charts with multi-series support (e.g., Temperature + Feels Like + Dew Point on same chart)
- Dual Y-axes for soil sensors (Moisture % on left, AD on right)
- Time range selector: 24 Hours, Daily, Weekly, Monthly, Yearly, 7 Days, 30 Days, Custom
- Date picker for navigation
- Max/min annotations on chart

### Auto-Refresh
- Poll `/index/home` every ~60 seconds to match gateway reporting interval
- Update "Reported X ago" counter in real-time (client-side timer)
- Charts refresh only on explicit user action (date change, range change)

---

## Data Flow

```
[Ecowitt Cloud API]
        │
        │ HTTPS
        ▼
[Our Backend Proxy]  ← handles auth, avoids CORS
        │
        │ JSON API
        ▼
[Our Frontend SPA]
        │
        ├─ On load: get_device_info + home + get_data
        ├─ Every 60s: home (refresh card values)
        └─ On user action: get_data (new date range)
```

### Backend Proxy Requirements
- Forward requests to `www.ecowitt.net` with user's session cookie or API key
- Cache device info (rarely changes)
- No data storage needed — pure pass-through
- Single config: Ecowitt credentials (session cookie or API key + application key)

---

## Key Implementation Notes

1. **Units come from the API** — Ecowitt returns values pre-converted to the user's configured units. No client-side conversion needed.
2. **Render cards dynamically** — The API response keys determine which cards to show. Don't hardcode sensor types.
3. **Empty values** — Chart data arrays contain empty strings `""` for gaps. Handle gracefully (null/skip in charts).
4. **`title_custom` vs `title`** — Users can rename sensors on ecowitt.net. Always prefer `title_custom` when non-empty.
5. **Chart data density** — ~290 points per 24h window. Longer ranges will have proportionally more points.
6. **Battery card is special** — It lists all sensors with voltages rather than showing a single metric. Render as a list, not a chart.
7. **`symbol` field** — In increment data: `1` = rising, `-1` = falling. Use for trend arrow direction.
8. **AD values** — Raw analog-digital readings shown alongside soil moisture %. Useful for diagnosing sensor issues.
