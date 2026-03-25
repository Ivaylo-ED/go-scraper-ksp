package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/gocolly/colly/v2"
	"github.com/gocolly/colly/v2/extensions"
)

type Product struct {
	Category    string
	Page        int
	Title       string
	Price       string
	Status      string
	Quantity    string
	Description string
	SKU         string
	Barcode     string
	Brand       string
	Link        string
}

type Progress struct {
	CategoryIndex int `json:"categoryIndex"`
	PageNum       int `json:"pageNum"`
}

var (
	baseURL       = "https://ksp-electronics.com"
	categorySlugs = []string{
		"zahranvaniya-pdp-platki",
		"elektronni-komponenti-i-baterii",
		"poluprovodnici-i-integralni-shemi",
		"servizno-oborudvane-i-instrumenti",
		"kabeli-i-nakraynici",
		"tv-audio-video",
		"stoyki-za-televizori-i-rezervni-chasti-za-doma",
		"led-podsvetki-i-lenti",
	}
	progressFile = "progress.json"
	csvFile      = "scraped-products.csv"
	mu           sync.Mutex
)

func saveProgress(categoryIndex, pageNum int) {
	data, _ := json.Marshal(Progress{CategoryIndex: categoryIndex, PageNum: pageNum})
	os.WriteFile(progressFile, data, 0644)
}

func loadProgress() Progress {
	if _, err := os.Stat(progressFile); err == nil {
		data, _ := os.ReadFile(progressFile)
		var p Progress
		json.Unmarshal(data, &p)
		return p
	}
	return Progress{CategoryIndex: 0, PageNum: 1}
}

func writeProductsToCSV(products []Product) {
	mu.Lock()
	defer mu.Unlock()

	var file *os.File
	var err error
	appendMode := false
	if _, err := os.Stat(csvFile); err == nil {
		appendMode = true
		file, err = os.OpenFile(csvFile, os.O_APPEND|os.O_WRONLY, 0644)
	} else {
		file, err = os.Create(csvFile)
	}
	if err != nil {
		log.Fatalf("Cannot open CSV file: %v", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()

	if !appendMode {
		header := []string{"Category", "Page", "Title", "Price", "Status", "Quantity", "Description", "SKU", "Barcode", "Brand", "Link"}
		writer.Write(header)
	}

	for _, p := range products {
		record := []string{
			p.Category, fmt.Sprintf("%d", p.Page), p.Title, p.Price, p.Status,
			p.Quantity, p.Description, p.SKU, p.Barcode, p.Brand, p.Link,
		}
		writer.Write(record)
	}
	fmt.Printf("Saved %d products to CSV.\n", len(products))
}

func main() {
	progress := loadProgress()
	allProducts := []Product{}
	var wg sync.WaitGroup
	productChan := make(chan Product, 100)

	// Handle graceful shutdown
	done := make(chan struct{})
	go func() {
		for p := range productChan {
			allProducts = append(allProducts, p)
		}
		close(done)
	}()

	c := colly.NewCollector(
		colly.Async(true),
		colly.AllowedDomains("ksp-electronics.com"),
	)
	extensions.RandomUserAgent(c)
	extensions.Referer(c)

	c.OnHTML("a.line-clamp-2, a.items.absolute.inset-0", func(e *colly.HTMLElement) {
		href := e.Request.AbsoluteURL(e.Attr("href"))
		if href != "" && strings.Count(href, "/") > 4 {
			wg.Add(1)
			go func(link string) {
				defer wg.Done()
				productCollector := c.Clone()
				productCollector.OnHTML("body", func(pe *colly.HTMLElement) {
					getText := func(label string) string {
						text := ""
						pe.ForEach("div, span, td, th, h2, h3, dt, dd, b, strong, p", func(_ int, el *colly.HTMLElement) {
							t := strings.TrimSpace(el.Text)
							if t == label || t == label+":" || strings.HasPrefix(t, label+":") {
								if strings.HasPrefix(t, label+":") {
									text = strings.TrimSpace(strings.TrimPrefix(t, label+":"))
								} else if el.DOM.Next().Length() > 0 {
									text = strings.TrimSpace(el.DOM.Next().Text())
								}
							}
						})
						return text
					}

					priceRaw := getText("Цена")
					price := priceRaw
					status := getText("Статус")
					quantity := getText("Налично количество")
					description := getText("Описание")
					sku := getText("Код на продукта")
					if sku == "" {
						sku = pe.ChildText("h1")
					}
					barcode := getText("Баркод")
					if barcode != "" {
						barcode = "\t" + barcode
					}
					brand := getText("Марка / Производител")
					title := pe.ChildText("h1")

					productChan <- Product{
						Category:    e.Request.Ctx.Get("category"),
						Page:        e.Request.Ctx.GetAny("page").(int),
						Title:       title,
						Price:       price,
						Status:      status,
						Quantity:    quantity,
						Description: description,
						SKU:         sku,
						Barcode:     barcode,
						Brand:       brand,
						Link:        link,
					}
				})
				productCollector.Visit(link)
				productCollector.Wait()
			}(href)
		}
	})

	for i := progress.CategoryIndex; i < len(categorySlugs); i++ {
		slug := categorySlugs[i]
		startPage := 1
		if i == progress.CategoryIndex {
			startPage = progress.PageNum
		}

		for pageNum := startPage; pageNum <= 100; pageNum++ {
			ctx := colly.NewContext()
			ctx.Put("category", slug)
			ctx.Put("page", pageNum)

			pageURL := fmt.Sprintf("%s/%s?perPage=100&page=%d", baseURL, slug, pageNum)
			fmt.Printf("Scraping Category: %s, Page: %d\n", slug, pageNum)
			err := c.Request("GET", pageURL, nil, ctx, nil)
			if err != nil {
				log.Printf("Failed to request %s: %v", pageURL, err)
				break
			}
			c.Wait()
			wg.Wait()
			if len(allProducts) == 0 {
				fmt.Println("No more products found. Moving to next category...")
				break
			}

			writeProductsToCSV(allProducts)
			allProducts = []Product{}
			saveProgress(i, pageNum+1)
		}
	}

	close(productChan)
	<-done
	fmt.Println("Scraping complete.")
	if _, err := os.Stat(progressFile); err == nil {
		os.Remove(progressFile)
	}
}