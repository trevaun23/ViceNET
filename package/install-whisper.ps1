# ViceNet - installs the bundled local Whisper (whisper.cpp server, MIT) into larp\bin\plugins\ViceNet\whisper\
# Usage: powershell -ExecutionPolicy Bypass -File install-whisper.ps1 -ViceNetDir "...\larp\bin\plugins\ViceNet" [-Model ggml-base.en.bin] [-Gpu]
# The dashboard's Whisper page does the same with one click.
param(
  [Parameter(Mandatory=$true)][string]$ViceNetDir,
  [string]$Model = "ggml-base.en.bin",
  [switch]$Gpu
)
$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$wd = Join-Path $ViceNetDir "whisper"
New-Item -ItemType Directory -Force -Path (Join-Path $wd "bin"), (Join-Path $wd "models") | Out-Null

Write-Host " Finding a whisper.cpp release with a Windows build..."
# Newer releases don't always ship the Windows zips, so walk the recent ones (newest first).
$asset = $null
try {
  $rels = Invoke-RestMethod -Uri "https://api.github.com/repos/ggml-org/whisper.cpp/releases?per_page=30" -Headers @{ "User-Agent" = "ViceNet" }
  foreach ($rel in $rels) {
    if ($rel.draft -or $rel.prerelease) { continue }
    $zips = $rel.assets | Where-Object { $_.name -like "*bin-x64*.zip" -and $_.name -notlike "*arm*" }
    if ($Gpu) { $asset = $zips | Where-Object { $_.name -like "*cublas-12*" } | Select-Object -First 1 }
    if (-not $asset) { $asset = $zips | Where-Object { $_.name -eq "whisper-bin-x64.zip" } | Select-Object -First 1 }
    if (-not $asset) { $asset = $zips | Where-Object { $_.name -notlike "*cublas*" } | Select-Object -First 1 }
    if ($asset) { Write-Host " whisper.cpp $($rel.tag_name): $($asset.name)"; break }
  }
} catch { Write-Host " (GitHub API not reachable, using the pinned v1.8.2 build)" }
if ($asset) { $url = $asset.browser_download_url }
elseif ($Gpu) { $url = "https://github.com/ggml-org/whisper.cpp/releases/download/v1.8.2/whisper-cublas-12.4.0-bin-x64.zip" }
else { $url = "https://github.com/ggml-org/whisper.cpp/releases/download/v1.8.2/whisper-bin-x64.zip" }
$zip = Join-Path $wd "whisper-bin.zip"
Write-Host " Downloading $url"
Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
Expand-Archive -Path $zip -DestinationPath (Join-Path $wd "bin") -Force
Remove-Item $zip
$exe = Get-ChildItem -Path (Join-Path $wd "bin") -Recurse -Filter "whisper-server.exe" | Select-Object -First 1
if (-not $exe) { throw "whisper-server.exe isn't in the release zip." }

$mp = Join-Path (Join-Path $wd "models") $Model
if (-not (Test-Path $mp) -or (Get-Item $mp).Length -lt 10MB) {
  Write-Host " Downloading the $Model model (100-550 MB)..."
  Invoke-WebRequest -Uri "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/$Model" -OutFile "$mp.part" -UseBasicParsing
  if ($Model -eq "ggml-base.en.bin") {
    $h = (Get-FileHash "$mp.part" -Algorithm SHA256).Hash.ToLower()
    if ($h -ne "a03779c86df3323075f5e796cb2ce5029f00ec8869eee3fdfb897afe36c6d002") { Remove-Item "$mp.part"; throw "The model download is damaged (checksum)." }
  }
  Move-Item -Force "$mp.part" $mp
}
Write-Host " Local Whisper installed: $($exe.FullName)"
Write-Host " ViceNet starts it with the game. Pick 'ViceNet Whisper (bundled, local)' for push-to-talk if it isn't already."
