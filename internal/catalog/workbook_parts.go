package catalog

import (
	"archive/zip"
	"errors"
	"path"
	"strings"

	"github.com/beevik/etree"
)

func WorkbookXML(file *zip.File) (*etree.Document, error) {
	if file == nil {
		return nil, errors.New("missing workbook part")
	}
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	doc := etree.NewDocument()
	if _, err = doc.ReadFrom(r); err != nil {
		return nil, err
	}
	if doc.Root() == nil {
		return nil, errors.New("empty workbook part")
	}
	return doc, nil
}

func WorkbookParts(archive *zip.Reader) (map[string]*zip.File, *zip.File, error) {
	files := make(map[string]*zip.File)
	for _, f := range archive.File {
		files[f.Name] = f
	}
	manifest, err := WorkbookXML(files["xl/workbook.xml"])
	if err != nil {
		return nil, nil, err
	}
	rels, err := WorkbookXML(files["xl/_rels/workbook.xml.rels"])
	if err != nil {
		return nil, nil, err
	}
	targets := make(map[string]string)
	styles := ""
	for _, rel := range rels.Root().ChildElements() {
		target := rel.SelectAttrValue("Target", "")
		if path.IsAbs(target) {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Join("xl", target)
		}
		targets[rel.SelectAttrValue("Id", "")] = target
		if strings.HasSuffix(rel.SelectAttrValue("Type", ""), "/styles") {
			styles = target
		}
	}
	sheets := map[string]*zip.File{}
	for _, sheet := range manifest.Root().FindElements("./sheets/sheet") {
		target := targets[sheet.SelectAttrValue("r:id", "")]
		if files[target] == nil {
			return nil, nil, errors.New("missing worksheet")
		}
		sheets[sheet.SelectAttrValue("name", "")] = files[target]
	}
	return sheets, files[styles], nil
}
