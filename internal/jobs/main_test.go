package jobs

import (
	"os"
	"testing"
	"time"
)

// Тести йдуть у київській зоні, як і сам сервіс (setKyivLocal у main.go).
//
// Runner рахує «сьогодні» за Києвом, а тест — через time.Now(). На машині в
// UTC ці дати розходяться щоночі від київської півночі, і тоді нічний CI
// червонів, а деплой зупинявся на тестах без жодної зміни в коді.
func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}
