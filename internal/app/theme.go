package app

import "github.com/ssh-manager/ssh-manager/internal/cell"

// Theme colors (dark, inspired by htop/btop/lazydocker).
var (
	colBg        = cell.Hex("#0d1117")
	colPanel     = cell.Hex("#161b22")
	colField     = cell.Hex("#21262d")
	colFieldFoc  = cell.Hex("#30363d")
	colBorder    = cell.Hex("#30363d")
	colText      = cell.Hex("#c9d1d9")
	colDim       = cell.Hex("#8b949e")
	colFaint     = cell.Hex("#6e7681")
	colGreen     = cell.Hex("#3fb950")
	colGreenDark = cell.Hex("#238636")
	colGreenBg   = cell.Hex("#14261a")
	colYellow    = cell.Hex("#d29922")
	colRed       = cell.Hex("#f85149")
	colBlue      = cell.Hex("#58a6ff")
	colWhite     = cell.Hex("#f0f6fc")
	colSelBg     = cell.Hex("#264f78")

	// Default colors of terminal panes.
	colTermFg = cell.Hex("#c9d1d9")
	colTermBg = cell.Hex("#0d1117")
)

func st(fg, bg cell.Color) cell.Style { return cell.Style{Fg: fg, Bg: bg} }

func bold(s cell.Style) cell.Style { s.Attr |= cell.Bold; return s }

var (
	sBase       = st(colText, colBg)
	sDim        = st(colDim, colBg)
	sFaint      = st(colFaint, colBg)
	sBorder     = st(colBorder, colBg)
	sBorderAct  = st(colGreen, colBg)
	sTitle      = bold(st(colGreen, colBg))
	sHeader     = st(colText, colPanel)
	sHeaderLogo = bold(st(colGreen, colPanel))
	sHeaderBtn  = st(colDim, colPanel)
	sStatus     = st(colDim, colPanel)
	sStatusKey  = bold(st(colBlue, colPanel))
	sModeTerm   = bold(st(colWhite, colGreenDark))
	sModeCmd    = bold(st(colBg, colYellow))
	sSelItem    = st(colGreen, colGreenBg)
	sTabActive  = bold(st(colGreen, colGreenBg))
	sTabNormal  = st(colText, colPanel)
	sModal      = st(colText, colPanel)
	sModalDim   = st(colDim, colPanel)
	sModalTitle = bold(st(colGreen, colPanel))
	sModalBdr   = st(colGreen, colPanel)
	sField      = st(colText, colField)
	sFieldFoc   = st(colWhite, colFieldFoc)
	sFieldDis   = st(colFaint, colPanel)
	sButton     = st(colText, colField)
	sButtonFoc  = bold(st(colWhite, colGreenDark))
	sMenuSel    = bold(st(colWhite, colGreenDark))
	sError      = st(colRed, colPanel)
	sWarn       = st(colYellow, colPanel)
	sOK         = st(colGreen, colPanel)
)
