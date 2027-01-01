package com.ulleo.ucm.viewer.shelf

import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Test

class ShelfColumnsTest {
    @Test fun downPreservesTheColumnUntilTheLastShortRow() {
        // Zero-based indices, as reported by both lazy grids.
        assertEquals(20, nextRow(17, 3, 23))
        assertEquals(22, nextRow(19, 3, 23))
        assertEquals(4, nextRow(1, 3, 23))
        assertEquals(5, nextRow(2, 3, 23))
        assertEquals(21, nextRow(20, 3, 21))
        assertEquals(21, nextRow(21, 3, 21))
        assertEquals(22, nextRow(22, 3, 23))
    }

    @Test fun phonePreservesListAndBigCoversAndTemporarilyLimitsTheWall() {
        fun phone(width: Int, saved: Int) = ShelfColumns(false, width.dp, false, saved)
        assertEquals(1, phone(360, 1).count)
        assertEquals(2, phone(360, 2).count)
        assertEquals(3, phone(360, 3).count)
        assertEquals(1..4, phone(360, 8).choices)
        assertEquals(4, phone(360, 8).count)
        assertEquals(8, phone(720, 8).count)
        assertEquals(8, phone(1400, 20).count)
    }

    @Test fun televisionDefaultsToSixOrThreeAndCanOverrideEither() {
        fun tv(width: Int, saved: Int = 0) = ShelfColumns(true, width.dp, width >= 670, saved)
        assertTrue(tv(960).automatic)
        assertEquals(3, tv(500).count)
        assertEquals(6, tv(670).count)
        assertEquals(6, tv(960).count)
        assertEquals(3..8, tv(960).choices)
        assertEquals(4, tv(500, 4).count)
        assertEquals(3, tv(960, 3).count)
        assertEquals(10, tv(1280, 10).count)
        assertEquals(3, tv(360, 10).count)
        assertFalse(tv(960, 6).automatic)
    }
}
