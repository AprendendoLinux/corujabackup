package dbdump

import (
	"os"
	"strings"
	"testing"
)

// Trigger, evento ou rotina com ";" no fim do corpo (0.0.92): o ";" sai só dentro dos blocos DELIMITER ;;.
func TestRenameMySQLDumpPontoEVirgulaNoCorpo(t *testing.T) {
	in := strings.Join([]string{
		"INSERT INTO `t` VALUES (1,'texto; */;;');",
		"DELIMITER ;;",
		"/*!50003 CREATE*/ /*!50017 DEFINER=`u`@`%`*/ /*!50003 TRIGGER `a` BEFORE UPDATE ON `ev` FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='x'; */;;",
		"/*!50106 CREATE*/ /*!50117 DEFINER=`u`@`%`*/ /*!50106 EVENT `e` ON SCHEDULE EVERY 1 DAY DO DELETE FROM t; */ ;;",
		"/*!50003 CREATE*/ /*!50003 TRIGGER `b` BEFORE INSERT ON `ev` FOR EACH ROW BEGIN",
		"  SET NEW.v = 1;",
		"END */;;",
		"/*!50003 CREATE*/ /*!50003 TRIGGER `c` BEFORE INSERT ON `ev` FOR EACH ROW SET NEW.v = 2 */;;",
		"DELIMITER ;",
		"INSERT INTO `t` VALUES (2,'outro; */;;');",
		"",
	}, "\n")
	var out strings.Builder
	if err := renameMySQLDump(strings.NewReader(in), &out, "db", "db", nil); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"SET MESSAGE_TEXT='x' */;;\n",
		"DELETE FROM t */ ;;\n",
		"  SET NEW.v = 1;\nEND */;;\n",
		"SET NEW.v = 2 */;;\n",
		"INSERT INTO `t` VALUES (1,'texto; */;;');\n", // dados nunca são tocados
		"INSERT INTO `t` VALUES (2,'outro; */;;');\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("faltou %q em:\n%s", want, got)
		}
	}
	// com um dump de verdade (CORUJA_TEST_TRG_DUMP), grava a saída para restaurar num MySQL de teste
	if p := os.Getenv("CORUJA_TEST_TRG_DUMP"); p != "" {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w, err := os.Create(p + ".corrigido")
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		if err := renameMySQLDump(f, w, "t2", "t2", nil); err != nil {
			t.Fatal(err)
		}
	}
}
