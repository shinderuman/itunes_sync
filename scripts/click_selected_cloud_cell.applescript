on run argv
	set expectedName to item 1 of argv
	tell application "System Events"
		tell process "Music"
			set trackTable to table 1 of scroll area 2 of splitter group 1 of window "ミュージック"
			set selectedRows to every row of trackTable whose selected is true
			if (count of selectedRows) is not 1 then error "選択行が一意ではありません"
			set targetRow to item 1 of selectedRows
			if (name of UI element 3 of targetRow) is not expectedName then error "選択曲が想定と違います"
			set cloudCell to UI element 5 of targetRow
			set cellPosition to position of cloudCell
			set cellSize to size of cloudCell
			set cellWidth to item 1 of cellSize
			set cellHeight to item 2 of cellSize
			if cellWidth is less than 8 or cellWidth is greater than 40 then error "クラウド列の幅が想定外です"
			if cellHeight is less than 20 or cellHeight is greater than 80 then error "クラウド列の高さが想定外です"
			set clickPoint to {(item 1 of cellPosition) + (cellWidth div 2), (item 2 of cellPosition) + (cellHeight div 2)}
		end tell
		click at clickPoint
		return (item 1 of clickPoint as text) & tab & (item 2 of clickPoint as text)
	end tell
end run
