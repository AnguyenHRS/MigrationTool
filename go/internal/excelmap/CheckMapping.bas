Attribute VB_Name = "MappingCheck"
Option Explicit

' oxi2ohip mapping template: checks every block of the "Mapping" sheet that excelmap.Write lays
' out (one block of 6 columns per mapping file; header "Old Code" in row 10, default value in
' row 7, data from row 11). One generic routine instead of one fixed routine per block, so a
' template with more or fewer mapping files needs no change here.
'
' Status of a row (column Status):
'   Conflict  - the same old code is on another row of the block mapped to another code (a V5
'               code can go to one OPERA Cloud code only); every such row is marked
'   Mapped    - "Mapped to" is a code of the block's list of new codes
'   checked   - "Mapped to" is empty and the old code itself is in the list (same code)
'   Not found - "Mapped to" is not in the list
'   TBA       - "Mapped to" is empty and the old code is not in the list
'   no list   - the block has no list of new codes (load the cloud lists before creating it)

Private Const DefaultRow As Long = 7
Private Const HeaderRow As Long = 10
Private Const FirstRow As Long = 11

Private tba As Long, notFound As Long, conflicts As Long

Public Sub CheckMapping()
    Dim ws As Worksheet
    Dim lastCol As Long, c As Long
    Dim summary As String

    tba = 0: notFound = 0: conflicts = 0
    Set ws = ThisWorkbook.Worksheets("Mapping")
    Application.ScreenUpdating = False
    lastCol = ws.Cells(HeaderRow, ws.Columns.Count).End(xlToLeft).Column
    For c = 1 To lastCol
        If Trim(CStr(ws.Cells(HeaderRow, c).Value)) = "Old Code" Then CheckBlock ws, c
    Next c
    Application.ScreenUpdating = True
    summary = conflicts & " Conflict, " & tba & " TBA, " & notFound & " Not found"
    ws.Range("A6").Value = "Checked: " & summary
    If Application.Interactive Then MsgBox "Mapping checked: " & summary & ".", vbInformation
End Sub

' CheckBlock checks one block whose "Old Code" column is c: Description c+1, Mapped to c+2,
' Status c+3, List of new codes c+4.
Private Sub CheckBlock(ws As Worksheet, c As Long)
    Dim list As Object, targets As Object, clash As Object
    Dim r As Long, lastRow As Long
    Dim code As String, mapped As String, target As String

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
        SetStatus ws.Cells(DefaultRow, c + 3), RowStatus(list, mapped, mapped)
    End If

    ' First pass: an old code on two rows going to two different codes (an empty Mapped to is
    ' the same code) is a conflict.
    Set targets = CreateObject("Scripting.Dictionary")
    Set clash = CreateObject("Scripting.Dictionary")
    targets.CompareMode = vbBinaryCompare
    clash.CompareMode = vbBinaryCompare
    lastRow = ws.Cells(ws.Rows.Count, c).End(xlUp).Row
    For r = FirstRow To lastRow
        code = Trim(CStr(ws.Cells(r, c).Value))
        If code <> "" Then
            target = Trim(CStr(ws.Cells(r, c + 2).Value))
            If target = "" Then target = code
            If Not targets.Exists(code) Then
                targets(code) = target
            ElseIf targets(code) <> target Then
                clash(code) = True
            End If
        End If
    Next r

    For r = FirstRow To lastRow
        code = Trim(CStr(ws.Cells(r, c).Value))
        If code = "" Then
            ClearStatus ws.Cells(r, c + 3)
        ElseIf clash.Exists(code) Then
            SetStatus ws.Cells(r, c + 3), "Conflict"
        Else
            mapped = Trim(CStr(ws.Cells(r, c + 2).Value))
            SetStatus ws.Cells(r, c + 3), RowStatus(list, code, mapped)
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

Private Sub SetStatus(cell As Range, status As String)
    cell.Value = status
    cell.Font.Color = RGB(0, 0, 0)
    cell.Font.Bold = False
    Select Case status
        Case "checked"
            cell.Interior.Color = RGB(0, 255, 0)
        Case "Mapped"
            cell.Interior.Color = RGB(255, 255, 0)
        Case "Conflict"
            cell.Interior.Color = RGB(255, 0, 0)
            cell.Font.Color = RGB(255, 255, 255)
            cell.Font.Bold = True
            conflicts = conflicts + 1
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
