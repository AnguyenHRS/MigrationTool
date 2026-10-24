# Builds vbaProject.bin (embedded in the mapping template) from CheckMapping.bas with Excel.
# Run it only after changing CheckMapping.bas, on a machine with Excel and "Trust access to the
# VBA project object model" on; commit both files. The workbook's code names stay Excel's
# defaults (ThisWorkbook, Sheet1), which excelmap.Write sets on its workbook too.
$ErrorActionPreference = 'Stop'
$bas = Join-Path $PSScriptRoot 'CheckMapping.bas'
$out = Join-Path $PSScriptRoot 'vbaProject.bin'
$tmp = Join-Path $env:TEMP ('oxi2ohip-vba-' + [guid]::NewGuid() + '.xlsm')

$xl = New-Object -ComObject Excel.Application
$xl.DisplayAlerts = $false
try {
    $wb = $xl.Workbooks.Add()
    while ($wb.Worksheets.Count -gt 1) { $wb.Worksheets.Item($wb.Worksheets.Count).Delete() }
    $wb.Worksheets.Item(1).Name = 'Mapping'
    $null = $wb.VBProject.VBComponents.Import($bas)
    $wb.SaveAs($tmp, 52) # xlOpenXMLWorkbookMacroEnabled
    $wb.Close($false)
} finally {
    $xl.Quit()
    [void][Runtime.InteropServices.Marshal]::ReleaseComObject($xl)
}

Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [IO.Compression.ZipFile]::OpenRead($tmp)
try {
    $in = $zip.GetEntry('xl/vbaProject.bin').Open()
    $file = [IO.File]::Create($out)
    $in.CopyTo($file)
    $file.Close()
    $in.Close()
} finally {
    $zip.Dispose()
    Remove-Item $tmp
}
Write-Output "wrote $out"
