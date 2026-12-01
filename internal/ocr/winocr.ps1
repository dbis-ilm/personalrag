# Text recognition for scanned PDFs with the Windows 10/11 APIs
# Windows.Data.Pdf (render a page) and Windows.Media.Ocr (read the image).
# Runs in Windows PowerShell 5.1. Writes one JSON document to -Out (UTF-8):
#   {"ok":true,"engine":"de-DE","languages":["de-DE"],"pages":[{"w":2480,"h":3508,"lines":[{"t":"text","x":10,"y":20,"w":300,"h":40}]}]}
#   {"ok":false,"code":"no-language|restricted|open|failed","error":"..."}
# Boxes are pixels of the rendered page, from the top left. This file is
# ASCII only: PowerShell 5.1 reads a script without a byte order mark in the
# ANSI code page.
param(
    [Parameter(Mandatory = $true)][string]$Out,
    [string]$Path = '',
    [int]$MaxPages = 500,
    [string]$Prefer = 'de-DE',
    [switch]$Probe
)
$ErrorActionPreference = 'Stop'

function Save($obj) {
    $json = $obj | ConvertTo-Json -Depth 8 -Compress
    [IO.File]::WriteAllText($Out, $json, (New-Object Text.UTF8Encoding $false))
}

# The message of the innermost exception: a failed task wraps it in an
# AggregateException that only says "One or more errors occurred".
function Msg($err) {
    $e = $err.Exception
    while ($null -ne $e.InnerException) { $e = $e.InnerException }
    $e.Message
}

function Fail($code, $message) {
    Save @{ ok = $false; code = $code; error = $message }
    exit 0
}

try {
    if ($ExecutionContext.SessionState.LanguageMode -ne 'FullLanguage') {
        Fail 'restricted' 'PowerShell runs in a restricted language mode (Constrained Language Mode or AppLocker)'
    }

    Add-Type -AssemblyName System.Runtime.WindowsRuntime
    $null = [Windows.Storage.StorageFile, Windows.Storage, ContentType = WindowsRuntime]
    $null = [Windows.Storage.Streams.InMemoryRandomAccessStream, Windows.Storage.Streams, ContentType = WindowsRuntime]
    $null = [Windows.Data.Pdf.PdfDocument, Windows.Data.Pdf, ContentType = WindowsRuntime]
    $null = [Windows.Data.Pdf.PdfPageRenderOptions, Windows.Data.Pdf, ContentType = WindowsRuntime]
    $null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Graphics.Imaging, ContentType = WindowsRuntime]
    $null = [Windows.Graphics.Imaging.SoftwareBitmap, Windows.Graphics.Imaging, ContentType = WindowsRuntime]
    $null = [Windows.Media.Ocr.OcrEngine, Windows.Media.Ocr, ContentType = WindowsRuntime]
    $null = [Windows.Globalization.Language, Windows.Globalization, ContentType = WindowsRuntime]

    # Waiting for WinRT operations: AsTask turns them into .NET tasks.
    $asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
    } | Select-Object -First 1
    $asTaskAction = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncAction'
    } | Select-Object -First 1
    function Await($operation, [Type]$type) {
        $task = $asTask.MakeGenericMethod($type).Invoke($null, @($operation))
        $null = $task.Wait(-1)
        $task.Result
    }
    function AwaitAction($action) {
        $task = $asTaskAction.Invoke($null, @($action))
        $null = $task.Wait(-1)
    }

    # The recognition language: the preferred one when installed, else the
    # languages of the user profile, else any installed one.
    $installed = @([Windows.Media.Ocr.OcrEngine]::AvailableRecognizerLanguages | ForEach-Object { $_.LanguageTag })
    $engine = $null
    foreach ($tag in $installed) {
        if ($tag -ieq $Prefer -or $tag -like (($Prefer -split '-')[0] + '-*')) {
            $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage((New-Object Windows.Globalization.Language $tag))
            break
        }
    }
    if ($null -eq $engine) { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages() }
    if ($null -eq $engine -and $installed.Count -gt 0) {
        $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage((New-Object Windows.Globalization.Language $installed[0]))
    }
    if ($null -eq $engine) {
        Fail 'no-language' 'no text recognition language is installed'
    }
    $tag = $engine.RecognizerLanguage.LanguageTag
    if ($Probe) {
        Save @{ ok = $true; engine = $tag; languages = $installed; pages = @() }
        exit 0
    }

    try {
        $file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($Path)) ([Windows.Storage.StorageFile])
        $doc = Await ([Windows.Data.Pdf.PdfDocument]::LoadFromFileAsync($file)) ([Windows.Data.Pdf.PdfDocument])
    } catch {
        Fail 'open' ('the PDF cannot be opened (damaged or protected by a password): ' + (Msg $_))
    }

    $maxSide = [Math]::Min([double]$engine::MaxImageDimension, 5000.0)
    $pages = New-Object System.Collections.ArrayList
    $count = [Math]::Min([int]$doc.PageCount, $MaxPages)
    for ($i = 0; $i -lt $count; $i++) {
        $page = $doc.GetPage($i)
        try {
            # The page size is in 1/96 inch: 300 dpi is 3.125 times that,
            # but never more than the engine reads.
            $scale = [Math]::Min(300.0 / 96.0, $maxSide / [Math]::Max($page.Size.Width, $page.Size.Height))
            $options = New-Object Windows.Data.Pdf.PdfPageRenderOptions
            $options.DestinationWidth = [uint32][Math]::Max(1, [Math]::Round($page.Size.Width * $scale))
            $options.DestinationHeight = [uint32][Math]::Max(1, [Math]::Round($page.Size.Height * $scale))
            $stream = New-Object Windows.Storage.Streams.InMemoryRandomAccessStream
            try {
                AwaitAction ($page.RenderToStreamAsync($stream, $options))
                $decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
                $bitmap = Await ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
                try {
                    $result = Await ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
                    $lines = New-Object System.Collections.ArrayList
                    foreach ($line in $result.Lines) {
                        $x0 = [double]::MaxValue; $y0 = [double]::MaxValue; $x1 = 0.0; $y1 = 0.0
                        foreach ($word in $line.Words) {
                            $r = $word.BoundingRect
                            $x0 = [Math]::Min($x0, $r.X); $y0 = [Math]::Min($y0, $r.Y)
                            $x1 = [Math]::Max($x1, $r.X + $r.Width); $y1 = [Math]::Max($y1, $r.Y + $r.Height)
                        }
                        if ($x1 -gt $x0) {
                            $null = $lines.Add(@{ t = $line.Text; x = $x0; y = $y0; w = $x1 - $x0; h = $y1 - $y0 })
                        }
                    }
                    $null = $pages.Add(@{ w = $bitmap.PixelWidth; h = $bitmap.PixelHeight; lines = $lines.ToArray() })
                } finally { $bitmap.Dispose() }
            } finally { $stream.Dispose() }
        } finally { $page.Dispose() }
    }
    Save @{ ok = $true; engine = $tag; languages = $installed; pages = $pages.ToArray() }
} catch {
    Fail 'failed' (Msg $_)
}
