#include "textflag.h"

// Windows gives the doubles of a call in X1 and X2, and Go's callbacks (syscall.NewCallback)
// read only the registers of whole numbers: these put them there, and go on.

TEXT fromPoint<>(SB), NOSPLIT|NOFRAME, $0
	MOVQ X1, DX
	MOVQ X2, R8
	MOVQ ·pointAsked(SB), AX
	JMP  AX

TEXT setValue<>(SB), NOSPLIT|NOFRAME, $0
	MOVQ X1, DX
	MOVQ ·valueSet(SB), AX
	JMP  AX

DATA ·fromPointAt(SB)/8, $fromPoint<>(SB)
GLOBL ·fromPointAt(SB), RODATA, $8

DATA ·setValueAt(SB)/8, $setValue<>(SB)
GLOBL ·setValueAt(SB), RODATA, $8
