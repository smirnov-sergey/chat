$ErrorActionPreference = 'Stop'

function Invoke-Checked {
    param([string]$Program, [string[]]$Arguments)

    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Program failed with exit code $LASTEXITCODE."
    }
}

function Get-ComposePort {
    param([string[]]$Compose, [string]$Service, [string]$Port)

    $binding = Invoke-Checked 'docker' ($Compose + @('port', $Service, $Port))
    if ($binding -match '^127\.0\.0\.1:(\d+)$') {
        return $Matches[1]
    }
    throw "Unexpected port mapping for $Service ($binding)."
}

function Get-FreePort {
    $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
    try {
        $listener.Start()
        return $listener.LocalEndpoint.Port
    } finally {
        $listener.Stop()
    }
}

$environmentNames = @(
    'POSTGRES_HOST', 'POSTGRES_PORT', 'POSTGRES_DB', 'POSTGRES_USER',
    'POSTGRES_PASSWORD', 'POSTGRES_SSLMODE', 'POSTGRES_TEST_DB',
    'CHAT_DEV_HTTP_PORT', 'CHAT_E2E_VITE_PORT', 'CHAT_E2E_BASE_URL'
)
$savedEnvironment = @{}
foreach ($name in $environmentNames) {
    $savedEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

$suffix = [guid]::NewGuid().ToString('N').Substring(0, 8)
$activeCompose = $null
Push-Location (Join-Path $PSScriptRoot '..')
try {
    if (-not (Test-Path -LiteralPath '.env' -PathType Leaf)) {
        throw 'Create .env from .env-example before running the suite.'
    }

    Write-Host '=== Backend: formatting, unit tests and vet ==='
    $unformatted = Invoke-Checked 'gofmt' @('-l', '.')
    if ($unformatted) {
        $unformatted | Write-Host
        throw 'Go files require formatting.'
    }
    Invoke-Checked 'go' @('vet', './...')
    Invoke-Checked 'go' @('test', '-count=1', '-v', './...')

    Write-Host '=== Frontend: dependencies, API, component tests and build ==='
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'ci')
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'run', 'api:check')
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'test')
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'run', 'build')
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'exec', '--', 'playwright', 'install', 'chromium')

    Write-Host '=== Start isolated development test stack ==='
    $activeCompose = @('compose', '--env-file', '.env', '-f', 'docker/docker-compose.dev.yml',
        '-f', 'docker/docker-compose.test.yml', '-p', "chat-test-$suffix")
    Invoke-Checked 'docker' ($activeCompose + @('up', '-d', '--build', '--wait'))

    $env:POSTGRES_HOST = '127.0.0.1'
    $env:POSTGRES_PORT = Get-ComposePort $activeCompose 'postgres' '5432'
    $env:POSTGRES_DB = Invoke-Checked 'docker' ($activeCompose + @('exec', '-T', 'postgres', 'printenv', 'POSTGRES_DB'))
    $env:POSTGRES_USER = Invoke-Checked 'docker' ($activeCompose + @('exec', '-T', 'postgres', 'printenv', 'POSTGRES_USER'))
    $env:POSTGRES_PASSWORD = Invoke-Checked 'docker' ($activeCompose + @('exec', '-T', 'postgres', 'printenv', 'POSTGRES_PASSWORD'))
    $env:POSTGRES_SSLMODE = 'disable'
    $env:POSTGRES_TEST_DB = 'chat_test'
    $env:CHAT_DEV_HTTP_PORT = Get-ComposePort $activeCompose 'app' '8080'

    Write-Host "PostgreSQL: $env:POSTGRES_PORT; backend: $env:CHAT_DEV_HTTP_PORT"
    Invoke-Checked 'docker' ($activeCompose + @('exec', '-T', 'postgres', 'createdb', '-U', $env:POSTGRES_USER, $env:POSTGRES_TEST_DB))
    Invoke-Checked 'docker' ($activeCompose + @('exec', '-T', 'app', 'go', 'run', './cmd/migrate', 'up'))

    Write-Host '=== Backend: integration tests ==='
    Invoke-Checked 'go' @('vet', '-tags=integration', './tests/integration')
    Invoke-Checked 'go' @('test', '-tags=integration', '-count=1', '-v', './tests/integration')

    Write-Host '=== Frontend: all browser tests ==='
    $env:CHAT_E2E_BASE_URL = $null
    $env:CHAT_E2E_VITE_PORT = Get-FreePort
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'run', 'test:e2e')

    Invoke-Checked 'docker' ($activeCompose + @('down', '--volumes'))
    $activeCompose = $null

    Write-Host '=== Production Compose: browser tests ==='
    $activeCompose = @('compose', '--env-file', '.env', '-f', 'docker/docker-compose.yml',
        '-f', 'docker/docker-compose.test.yml', '-p', "chat-prod-test-$suffix")
    Invoke-Checked 'docker' ($activeCompose + @('up', '-d', '--build'))
    $productionPort = Get-ComposePort $activeCompose 'app' '8080'
    $env:CHAT_E2E_BASE_URL = "http://127.0.0.1:$productionPort"
    Invoke-Checked 'curl.exe' @('-fsS', '--retry', '20', '--retry-connrefused', '--retry-delay', '1',
        '--max-time', '5', "$env:CHAT_E2E_BASE_URL/api/health")
    Invoke-Checked 'npm.cmd' @('--prefix', 'frontend', 'run', 'test:e2e', '--', 'direct-conversation', 'message-deletion')
} finally {
    try {
        if ($activeCompose) {
            Invoke-Checked 'docker' ($activeCompose + @('down', '--volumes'))
        }
    } finally {
        foreach ($name in $environmentNames) {
            [Environment]::SetEnvironmentVariable($name, $savedEnvironment[$name], 'Process')
        }
        Pop-Location
    }
}

Write-Host 'All tests passed.' -ForegroundColor Green
