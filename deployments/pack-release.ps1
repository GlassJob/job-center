# 在 Windows 上一键交叉编译 Linux 二进制并打 zip 发布包（只产出压缩包）。
# 用法:
#   .\deployments\pack-release.ps1
#   .\deployments\pack-release.ps1 -Arch arm64
#   .\deployments\pack-release.ps1 -Version v0.1.0
param(
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"
$Root = Resolve-Path (Join-Path $PSScriptRoot "..")
Set-Location $Root

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "未找到 go，请先安装 Go 并加入 PATH"
}

if (-not $Version) {
    $Version = (Get-Date -Format "yyyyMMdd-HHmmss")
}

$OutName = "job-center-linux-$Arch-$Version"
$DistDir = Join-Path $Root "dist"
$ZipPath = Join-Path $DistDir "$OutName.zip"
$Stage = Join-Path $DistDir ".pack-stage-$OutName"
$BinOut = Join-Path $Stage "$OutName\bin\job-center"
$PkgRoot = Join-Path $Stage $OutName

try {
    Write-Host "==> build linux/$Arch"
    if (Test-Path $Stage) { Remove-Item $Stage -Recurse -Force }
    New-Item -ItemType Directory -Force -Path (Split-Path $BinOut) | Out-Null
    $env:GOOS = "linux"
    $env:GOARCH = $Arch
    $env:CGO_ENABLED = "0"
    $LdFlags = "-s -w -X github.com/GlassJob/job-center/internal/version.Version=$Version"
    & go build -trimpath -ldflags $LdFlags -o $BinOut ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }

    Write-Host "==> stage package"
    New-Item -ItemType Directory -Force -Path (Join-Path $PkgRoot "deployments\systemd") | Out-Null

    Copy-Item (Join-Path $Root "configs\config.example.yaml") (Join-Path $PkgRoot "config.yaml") -Force
    Copy-Item (Join-Path $Root "deployments\systemd\job-center.service") (Join-Path $PkgRoot "deployments\systemd\job-center.service") -Force

    $InstallSrc = Join-Path $Root "deployments\systemd\install.sh"
    $InstallDst = Join-Path $PkgRoot "deployments\systemd\install.sh"
    $InstallText = [System.IO.File]::ReadAllText($InstallSrc) -replace "`r`n", "`n" -replace "`r", "`n"
    [System.IO.File]::WriteAllText($InstallDst, $InstallText, (New-Object System.Text.UTF8Encoding $false))

    $DeployTxt = @"
GlassJob job-center 发布包（linux/$Arch）
线上目录: 与发布包同级的 job-center（必须已存在，脚本不会创建该目录）
  例如解压在 /var/www/job-center-linux-... 时，安装到 /var/www/job-center

首次安装:
  unzip 到临时目录后:
    chmod +x bin/job-center deployments/systemd/install.sh
    sudo bash deployments/systemd/install.sh
    # secret 为空时 install 会 gen-secret 写入；DSN 已配时会 bootstrap 并打印 client_id + secret
    sudo vim <同级 job-center>/config.yaml   # 若 DSN 当时为空，改完后执行下一行
    sudo <同级 job-center>/bin/job-center bootstrap -config <同级 job-center>/config.yaml
    sudo systemctl start job-center

手动:
  job-center gen-secret
  job-center bootstrap -config <同级 job-center>/config.yaml   # 打印 client_id + secret

更新（推荐）:
  解压新包到临时目录（不要直接覆盖线上 config.yaml），然后:
    sudo bash /path/to/new-package/deployments/systemd/install.sh
  脚本会: 备份旧 bin、覆盖二进制、刷新 unit，保留已有 config/secret；
  服务已在运行则自动 restart。BIN_BACKUP_KEEP 默认 5。

说明:
- MySQL 需事先可用；迁移由进程启动时自动执行
- 明文 bootstrap secret 不进应用日志
"@ -replace "`r`n", "`n"
    [System.IO.File]::WriteAllText((Join-Path $PkgRoot "DEPLOY.txt"), $DeployTxt, (New-Object System.Text.UTF8Encoding $false))

    Write-Host "==> zip $ZipPath"
    New-Item -ItemType Directory -Force -Path $DistDir | Out-Null
    if (Test-Path $ZipPath) { Remove-Item $ZipPath -Force }
    # 压缩包内顶层为 OutName/，便于解压
    Compress-Archive -Path $PkgRoot -DestinationPath $ZipPath -Force
}
finally {
    if (Test-Path $Stage) {
        Remove-Item $Stage -Recurse -Force
    }
}

Write-Host ""
Write-Host "done: $ZipPath"
