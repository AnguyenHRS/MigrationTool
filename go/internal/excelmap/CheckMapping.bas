Attribute VB_Name = "MappingCheck"
Option Explicit

' oxi2ohip mapping template: checks every block of the "Mapping" sheet that excelmap.Write lays
' out (one block of 6 columns per mapping file; header "Old Code" in row 10, default value in
' row 7, data from row 11). One generic routine instead of one fixed routine per block, so a
' template with more or fewer mapping files needs no change here.
'
' Status of a row (column Status):
'   Mapped    - "Mapped to" is a code of the block's list of new codes
'   checked   - "Mapped to" is empty and the old code itself is in the list (same code)
'   Not found - "Mapped to" is not in the list
'   TBA       - "Mapped to" is empty and the old code is not in the list
'   no list   - the block has no list of new codes (load the cloud lists before creating it)

Private Const DefaultRow As Long = 7
Private Const HeaderRow As Long = 10
Private Const FirstRow As Long = 11

Public Sub CheckMapping()
    Dim ws As Worksheet
    Dim lastCol As Long, c As Long
    Dim tba As Long, notFound As Long

    Set ws = ThisWorkbook.Worksheets("Mapping")
    Application.ScreenUpdating = False
    lastCol = ws.Cells(HeaderRow, ws.Columns.Count).End(xlToLeft).Column
    For c = 1 To lastCol
        If Trim(CStr(ws.Cells(HeaderRow, c).Value)) = "Old Code" Then CheckBlock ws, c, tba, notFound
    Next c
    Application.ScreenUpdating = True
    ThisWorkbook.Worksheets("Mapping").Range("A6").Value = "Checked: " & tba & " TBA, " & notFound & " Not found"
    If Application.Interactive Then MsgBox "Mapping checked: " & tba & " TBA, " & notFound & " Not found.", vbInformation
End Sub

' CheckBlock checks one block whose "Old Code" column is c: Description c+1, Mapped to c+2,
' Status c+3, List of new codes c+4.
Private Sub CheckBlock(ws As Worksheet, c As Long, ByRef tba As Long, ByRef notFound As Long)
    Dim list As Object
    Dim r As Long, lastRow As Long
    Dim code As String, mapped As String

    Set list = CreateObject("Scripting.Dictionary")
    list.CompareMode = vbBinaryCompare ' OPERA Cloud codes are case sensitive
    lastRow = ws.Cells(ws.Rows.Count, c + 4).End(xlUp).Row
    For r = FirstRow To lastRow
        code = Trim(CStr(ws.Cells(r, c + 4).Value))
        If code <> "" Then list(code) = True
    Next r

    ' The default value is sent for unmapped codes, so it must be in the list too.
    mapped = Trim(CStr(ws.Cells(DefaultRow, c + 2).Value))
    If mapped = "" Then
        ClearStatus ws.Cells(DefaultRow, c + 3)
    Else
        SetStatus ws.Cells(DefaultRow, c + 3), RowStatus(list, mapped, mapped), tba, notFound
    End If

    lastRow = ws.Cells(ws.Rows.Count, c).End(xlUp).Row
    For r = FirstRow To lastRow
        code = Trim(CStr(ws.Cells(r, c).Value))
        If code = "" Then
            ClearStatus ws.Cells(r, c + 3)
        Else
            mapped = Trim(CStr(ws.Cells(r, c + 2).Value))
            SetStatus ws.Cells(r, c + 3), RowStatus(list, code, mapped), tba, notFound
        End If
    Next r
End Sub

Private Function RowStatus(list As Object, code As String, mapped As String) As String
    If list.Count = 0 Then
        RowStatus = "no list"
    ElseIf mapped <> "" Then
        If list.Exists(mapped) Then RowStatus = "Mapped" Else RowStatus = "Not found"
    ElseIf list.Exists(code) Then
        RowStatus = "checked"
    Else
        RowStatus = "TBA"
    End If
End Function

Private Sub SetStatus(cell As Range, status As String, ByRef tba As Long, ByRef notFound As Long)
    cell.Value = status
    Select Case status
        Case "checked"
            cell.Interior.Color = RGB(0, 255, 0)
        Case "Mapped"
            cell.Interior.Color = RGB(255, 255, 0)
        Case "Not found"
            cell.Interior.Color = RGB(255, 0, 0)
            notFound = notFound + 1
        Case "TBA"
            cell.Interior.Color = RGB(255, 0, 0)
            tba = tba + 1
        Case Else
            cell.Interior.Color = RGB(217, 217, 217)
    End Select
End Sub

Private Sub ClearStatus(cell As Range)
    cell.Value = ""
    cell.Interior.Pattern = xlNone
End Sub
