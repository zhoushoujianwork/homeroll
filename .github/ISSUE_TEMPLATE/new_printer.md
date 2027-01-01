---
name: New Photo Printer Plugin
about: Propose or contribute a Go photo printer driver under core/pkg/photoprint/
title: "[Printer] "
labels: enhancement, plugin
---

## Printer Model & Manufacturer
<!-- e.g. Canon SELPHY CP1500, Epson PictureMate, Fujifilm Instax Link, DNP DS-RX1HS -->

## Transport & Discovery Protocol
- [ ] Local LAN IPP / IPPS (Bonjour / mDNS)
- [ ] USB / OS Print Spooler
- [ ] Other (describe):

## Supported Paper Sizes & Media Formats
<!-- e.g. 100 x 148 mm Postcard, 89 x 119 mm L-size, JPEG / sRGB / ICC profile notes -->

## Status Readback & Safety
- Can the driver query printer/paper readiness and job terminal state read-only?
- How does it avoid duplicate prints if a response times out?
- Reference docs / public protocol spec links:

## Verification Plan
<!-- Describe simulated tests (`go test -race ./pkg/photoprint/...`) and whether you have physical hardware to test with synthetic images. Never share real family photos or private network details. -->
