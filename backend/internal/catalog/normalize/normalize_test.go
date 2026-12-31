package normalize

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

const (
	firstCheck  = "2026-12-16T09:30:00Z"
	secondCheck = "2026-12-17T09:45:00Z"
)

var (
	model = store.ModelIdentity{
		ModelKey: store.ModelKey{ManufacturerCode: "A-01", Revision: "2.0"}, Brand: "Fixture", Variant: "Kit",
	}
	height = FieldKey{Name: "height"}
	bios   = FieldKey{Name: "bios"}
)

func TestCAT02OfficialValueAndDifference(t *testing.T) {
	in := fixtureInput(t, []occurrence{
		rawField("Корпус", "Высота, см", `"11"`, "см"),
		rawField("Упаковка", "Высота, см", `"30"`, "см"),
	}, []occurrence{rawField("Корпус", "высота, ММ", `112`, "mm")}, Found)

	result := normalizeFixture(t, in)
	selected := requireField(t, result, height, OfficialValue, "112")
	if result.Passport.NormalizerVersion != NormalizerVersion || !result.Admitted() ||
		selected.Value.Unit != "мм" || selected.Value.Evidence.URL != "https://maker.example/model#field" ||
		selected.Value.Evidence.ObservedAt != secondCheck || selected.Value.Evidence.Record.Checksum != "maker-current" {
		t.Fatalf("unexpected official passport: %#v", result)
	}
	if len(result.Differences) != 1 {
		t.Fatalf("expected one discrepancy: %#v", result.Differences)
	}
	diff := result.Differences[0]
	if diff.Key != height || string(diff.WhiteWind.Evidence.Original) != `"11"` ||
		string(diff.WhiteWind.Data) != "110" || *diff.WhiteWind.Evidence.Unit != "см" ||
		diff.WhiteWind.Evidence.Record.SKU != "G1" || string(diff.Manufacturer.Data) != "112" {
		t.Fatalf("discrepancy lost the source values: %#v", diff)
	}

	in.Manufacturer = makeRecord(t, store.Manufacturer, model, Found, secondCheck,
		[]occurrence{rawField("Корпус", "Высота, мм", `"110,00"`, "мм")})
	equal := normalizeFixture(t, in)
	requireField(t, equal, height, OfficialValue, "110")
	if len(equal.Differences) != 0 {
		t.Fatalf("equal measurements differ after normalization: %#v", equal.Differences)
	}
}

func TestCAT03FallbackOnlyForVerifiedCondition(t *testing.T) {
	withRadiator := FieldKey{Name: "height", Condition: "with_radiator"}
	whiteWind := []occurrence{
		rawField("Корпус", "Высота, см", `"11"`, "см"),
		rawField("С радиатором", "Высота, см", `"9,075"`, "см"),
	}
	in := fixtureInput(t, whiteWind, nil, FieldMissing)
	in.Profile.Fields = append(in.Profile.Fields, FieldRule{
		Key: withRadiator, WhiteWind: &Selector{Section: "С радиатором", Name: "Высота, см"},
		Manufacturer: &Selector{Section: "С радиатором", Name: "Высота, мм"}, Unit: "мм",
	})
	in.VerifiedMissing = []FieldKey{withRadiator}
	first := normalizeFixture(t, in)
	fallback := requireField(t, first, withRadiator, VerifiedFallback, "90.75")
	if fallback.MissingIn == nil || fallback.MissingIn.Checksum != "maker-current" || first.Admitted() ||
		!reflect.DeepEqual(first.Exclusions, []Exclusion{{Code: MissingRequiredField, Key: height}}) {
		t.Fatalf("absence of one condition authorized another: %#v", first)
	}

	in.Manufacturer = makeRecord(t, store.Manufacturer, model, Found, secondCheck, []occurrence{
		rawField("Корпус", "Высота, мм", `112`, "мм"),
		rawField("С радиатором", "Высота, мм", `91`, "мм"),
	})
	in.Previous = &first.Passport
	in.VerifiedMissing = nil
	second := normalizeFixture(t, in)
	requireField(t, second, withRadiator, OfficialValue, "91")
	requireField(t, second, height, OfficialValue, "112")
	if !second.Admitted() {
		t.Fatalf("official parameters must be admitted: %#v", second.Exclusions)
	}

	in.Manufacturer = makeRecord(t, store.Manufacturer, model, FieldMissing, secondCheck, nil)
	in.Previous, in.VerifiedMissing = nil, []FieldKey{withRadiator}
	if repeat := normalizeFixture(t, in); !reflect.DeepEqual(first, repeat) {
		t.Fatalf("repeated observations and profile produced a different result: %#v", repeat)
	}
}

func TestCoolingFallbackPreservesGroupedValues(t *testing.T) {
	in := fixtureInput(t, nil, nil, FieldMissing)
	in.Profile.Fields = nil
	fields := []struct {
		name  string
		value string
	}{
		{"Сокет", `"LGA1851, AM5, AM4"`},
		{"Напряжение питания", `"7 В, 12 В"`},
		{"Воздушный поток", `"61,25 CFM"`},
		{"Коннектор", `"4 pin, SATA"`},
	}
	var observations []occurrence
	for _, field := range fields {
		key := FieldKey{Name: field.name}
		selector := &Selector{Section: "Охлаждение", Name: field.name}
		in.Profile.Fields = append(in.Profile.Fields, FieldRule{Key: key, WhiteWind: selector})
		in.VerifiedMissing = append(in.VerifiedMissing, key)
		observations = append(observations, rawField(selector.Section, field.name, field.value, ""))
	}
	in.WhiteWind = *makeRecord(t, store.WhiteWind, model, NotChecked, firstCheck, observations)
	result := normalizeFixture(t, in)
	if len(result.Passport.Fields) != len(fields) {
		t.Fatalf("unexpected cooling passport: %+v", result)
	}
	for _, field := range fields {
		requireField(t, result, FieldKey{Name: field.name}, VerifiedFallback, field.value)
	}
}

func TestCoolingAirflowComparesSingleMeasurement(t *testing.T) {
	key := FieldKey{Name: "airflow"}
	for _, tt := range []struct {
		name, source, unit, want string
	}{
		{"decimal comma", "59,46 CFM", "", "59.46"},
		{"decimal point", "72.73 CFM", "", "72.73"},
		{"unit conflict", "59,46 CFM", "m³/h", ""},
		{"conditional values", "60.6 CFM; 48.3 CFM с LSP", "", ""},
		{"missing unit", "59,46", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, []occurrence{
				rawField("", "Воздушный поток:", strconv.Quote(tt.source), tt.unit),
			}, []occurrence{rawField("", "Airflow", `80`, "CFM")}, Found)
			in.Profile.Fields = []FieldRule{{
				Key: key, Unit: "CFM",
				WhiteWind: &Selector{Name: "Воздушный поток:"}, Manufacturer: &Selector{Name: "Airflow"},
			}}
			result := normalizeFixture(t, in)
			requireField(t, result, key, OfficialValue, "80")
			if tt.want == "" {
				if len(result.Differences) != 0 || len(result.Reviews) != 1 {
					t.Fatalf("ambiguous retailer value must go to review: %#v", result)
				}
				return
			}
			if len(result.Differences) != 1 || string(result.Differences[0].WhiteWind.Data) != tt.want {
				t.Fatalf("retailer measurement was not compared: %#v", result)
			}
		})
	}
}

func TestCAT04UnavailableManufacturer(t *testing.T) {
	in := fixtureInput(t, []occurrence{rawField("Корпус", "Высота, см", `"11"`, "см")}, nil, Unavailable)
	in.VerifiedMissing = []FieldKey{height}
	in.Manufacturer = makeRecord(t, store.Manufacturer, store.ModelIdentity{ModelKey: model.ModelKey}, Unavailable, secondCheck, nil)
	newSKU := normalizeFixture(t, in)
	if newSKU.ManufacturerStatus != Unavailable || newSKU.Admitted() || len(newSKU.Passport.Fields) != 0 ||
		len(newSKU.Reviews) != 1 || newSKU.Reviews[0].Code != ReviewUnavailable {
		t.Fatalf("source failure was treated as a documented gap: %#v", newSKU)
	}

	official := makeRecord(t, store.Manufacturer, model, Found, firstCheck,
		[]occurrence{rawField("Корпус", "Высота, мм", `112`, "мм")})
	previousInput := in
	previousInput.Manufacturer = official
	previous := normalizeFixture(t, previousInput)
	in.Previous = &previous.Passport
	retained := normalizeFixture(t, in)
	field := requireField(t, retained, height, RetainedValue, "112")
	if !retained.Admitted() || field.Value.Evidence.ObservedAt != firstCheck ||
		field.Value.Evidence.Record.ObservedAt != firstCheck || retained.Reviews[0].Record.ObservedAt != secondCheck {
		t.Fatalf("latest attempt replaced prior provenance: %#v", retained)
	}
	field.Value.Data[0] = '9'
	field.Value.Evidence.Original[0] = '9'
	*field.Value.Evidence.Unit = "cm"
	requireField(t, previous, height, OfficialValue, "112")
	if got := previous.Passport.Fields[0].Value.Evidence; string(got.Original) != "112" || *got.Unit != "мм" {
		t.Fatalf("normalization aliased previous passport evidence: %#v", got)
	}

	for _, reported := range []store.ModelIdentity{
		{ModelKey: store.ModelKey{ManufacturerCode: model.ManufacturerCode, Revision: "1.0"}},
		{ModelKey: model.ModelKey, Brand: "Another"},
	} {
		attempt := in
		attempt.Manufacturer = makeRecord(t, store.Manufacturer, reported, Unavailable, secondCheck, nil)
		if other := normalizeFixture(t, attempt); other.ManufacturerStatus != Mismatch || other.Admitted() {
			t.Fatalf("unavailable check belonged to a different model: %#v", other)
		}
	}
	in.WhiteWind.SKU = "G2"
	if other := normalizeFixture(t, in); other.Admitted() || len(other.Passport.Fields) != 0 {
		t.Fatalf("inherited technical passport through a different SKU: %#v", other)
	}
}

func TestCAT05MismatchedIdentityStartsReview(t *testing.T) {
	otherRevision, otherVariant, unknownVariant, otherBrand := model, model, model, model
	otherRevision.Revision = "1.0"
	otherVariant.Variant = "Single"
	unknownVariant.Variant = ""
	otherBrand.Brand = "Another"
	for name, other := range map[string]store.ModelIdentity{
		"revision": otherRevision, "variant": otherVariant, "unknown_variant": unknownVariant, "brand": otherBrand,
	} {
		t.Run(name, func(t *testing.T) {
			in := fixtureInput(t, []occurrence{rawField("Корпус", "Высота, см", `"11"`, "см")}, nil, Found)
			in.Manufacturer = makeRecord(t, store.Manufacturer, other, Found, secondCheck,
				[]occurrence{rawField("Корпус", "Высота, мм", `112`, "мм")})
			in.VerifiedMissing = []FieldKey{height}
			result := normalizeFixture(t, in)
			if result.ManufacturerStatus != Mismatch || result.Admitted() || len(result.Passport.Fields) != 0 ||
				len(result.Reviews) != 1 || result.Reviews[0].Code != ReviewMismatch || result.Reviews[0].Record.Model != other {
				t.Fatalf("unexpected cross-model match: %#v", result)
			}
		})
	}
}

func TestCAT06ProfileAdmissionAndColor(t *testing.T) {
	in := fixtureInput(t, []occurrence{rawField("Подсветка", "Цвет", `"Красный"`, "")}, []occurrence{
		rawField("Корпус", "Высота, мм", `0`, "мм"),
		rawField("Прошивка", "Версия BIOS", `null`, ""),
		rawField("Корпус", "Основной цвет", `"Green"`, ""),
	}, Found)
	in.Profile.Fields = append(in.Profile.Fields, FieldRule{
		Key: bios, Manufacturer: &Selector{Section: "Прошивка", Name: "Версия BIOS"},
	})
	missingColor := normalizeFixture(t, in)
	requireField(t, missingColor, height, OfficialValue, "0")
	if !missingColor.Admitted() || missingColor.Passport.Color != nil || len(missingColor.Passport.Fields) != 1 {
		t.Fatalf("BIOS and color must stay unknown without blocking admission: %#v", missingColor)
	}

	white, main := rawField("Корпус", "Цвет", `"Белый"`, ""),
		rawField("Корпус", "Основной цвет", `"Black, белый, черный"`, "")
	in.WhiteWind = *makeRecord(t, store.WhiteWind, model, "", secondCheck, []occurrence{white, main})
	colored := normalizeFixture(t, in)
	if color := colored.Passport.Color; color == nil || !reflect.DeepEqual(color.Values, []string{"белый", "чёрный"}) ||
		color.Evidence.Record.SKU != "G1" || string(color.Evidence.Original) != `"Black, белый, черный"` {
		t.Fatalf("finish color or its original source is wrong: %#v", color)
	}
	in.Profile.AllowedBrands = []string{"Different"}
	unknown := normalizeFixture(t, in)
	if unknown.Admitted() || !reflect.DeepEqual(unknown.Exclusions, []Exclusion{{Code: UnknownBrand}}) {
		t.Fatalf("unknown brand was admitted: %#v", unknown)
	}
}

func TestWhiteWindColorSeparatorsAndLighting(t *testing.T) {
	for _, test := range []struct {
		name       string
		mainColor  string
		want       []string
		fieldName  string
		fieldValue string
		order      int
	}{
		{
			name: "line breaks", mainColor: "Black\r\nWhite\nТёмно-синий",
			want: []string{"белый", "тёмно-синий", "чёрный"}, fieldName: "Основной цвет",
			fieldValue: "Black\r\nWhite\nТёмно-синий", order: 1,
		},
		{
			name: "finish with RGB", mainColor: "Black + RGB",
			want: []string{"чёрный"}, fieldName: "Основной цвет", fieldValue: "Black + RGB", order: 1,
		},
		{
			name: "lighting only in main color", mainColor: "RGB + подсветка",
			want: []string{"серо-зелёный"}, fieldName: "Цвет, используемый в оформлении",
			fieldValue: "Серо-зелёный", order: 2,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rawColor, err := json.Marshal(test.mainColor)
			if err != nil {
				t.Fatal(err)
			}
			in := fixtureInput(t, []occurrence{
				rawField("Корпус", "Основной цвет", string(rawColor), ""),
				rawField("Корпус", "Цвет, используемый в оформлении", `"Серо-зелёный"`, ""),
				rawField("Корпус", "Цвет", `"Красный"`, ""),
			}, []occurrence{rawField("Корпус", "Высота, мм", "112", "мм")}, Found)

			result := normalizeFixture(t, in)
			color := result.Passport.Color
			if color == nil {
				t.Fatal("finish color is missing")
			}
			if !reflect.DeepEqual(color.Values, test.want) || !result.Admitted() {
				t.Fatalf("expected finish %q and admission, got %q with exclusions %v", test.want, color.Values, result.Exclusions)
			}
			provenance := color.Evidence
			var original string
			if err := json.Unmarshal(provenance.Original, &original); err != nil {
				t.Fatal(err)
			}
			if provenance.Record.Source != store.WhiteWind || provenance.Record.SKU != "G1" ||
				provenance.Name != test.fieldName || provenance.Order != test.order || original != test.fieldValue ||
				provenance.URL != "https://store.example/item#field" || provenance.ObservedAt != secondCheck {
				t.Fatalf("finish color lost its provenance: %#v", provenance)
			}

			in.Manufacturer = makeRecord(t, store.Manufacturer, model, Found, secondCheck, nil)
			incomplete := normalizeFixture(t, in)
			if incomplete.Admitted() || incomplete.Passport.Color == nil ||
				!reflect.DeepEqual(incomplete.Exclusions, []Exclusion{{Code: MissingRequiredField, Key: height}}) {
				t.Fatalf("finish color stood in for a required field: %#v", incomplete)
			}
		})
	}
}

func TestUnresolvedMeasurementsDoNotFallback(t *testing.T) {
	for name, officialFields := range map[string][]occurrence{
		"ambiguous": {
			rawField("Корпус", "Высота, мм", `112`, "мм"),
			rawField("Корпус", "Высота, мм", `115`, "мм"),
		},
		"incompatible_units": {rawField("Корпус", "Высота, мм", `112`, "Гбит/с")},
	} {
		t.Run(name, func(t *testing.T) {
			in := fixtureInput(t, []occurrence{rawField("Корпус", "Высота, см", `"11"`, "см")}, officialFields, Found)
			in.VerifiedMissing = []FieldKey{height}
			result := normalizeFixture(t, in)
			if result.Admitted() || len(result.Reviews) != 1 || result.Reviews[0].Code != ReviewField ||
				len(result.Reviews[0].Occurrences) != len(officialFields) {
				t.Fatalf("unusable evidence did not reach review: %#v", result)
			}
		})
	}
}

func fixtureInput(t *testing.T, retailer, official []occurrence, status CheckStatus) Input {
	t.Helper()
	return Input{
		WhiteWind:    *makeRecord(t, store.WhiteWind, model, "", secondCheck, retailer),
		Manufacturer: makeRecord(t, store.Manufacturer, model, status, secondCheck, official),
		Profile: Profile{Category: "test", AllowedBrands: []string{"Fixture"}, Fields: []FieldRule{{
			Key: height, WhiteWind: &Selector{Section: "Корпус", Name: "Высота, см"},
			Manufacturer: &Selector{Section: "Корпус", Name: "Высота, мм"}, Unit: "мм", Required: true,
		}}},
	}
}

func makeRecord(t *testing.T, source store.Source, identity store.ModelIdentity, status CheckStatus, date string, fields []occurrence) *store.Record {
	t.Helper()
	url, sku, checksum := "https://maker.example/model", "", "maker-current"
	if source == store.WhiteWind {
		url, sku, checksum = "https://store.example/item", "G1", "retailer-current"
	}
	fields = slices.Clone(fields)
	for i := range fields {
		fields[i].Source = url + "#field"
		fields[i].ObservedAt = date
		fields[i].Order = i + 1
	}
	payload, err := json.Marshal(map[string]any{
		"category": "test", "url": url, "status": status, "fields": fields,
		"manufacturerCode": identity.ManufacturerCode, "revision": identity.Revision,
		"brand": identity.Brand, "variant": identity.Variant, "sku": sku,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &store.Record{SKU: sku, Model: identity, ObservedAt: date, Payload: payload, Checksum: checksum}
}

func rawField(section, name, value, unit string) occurrence {
	field := occurrence{Section: section, Name: name, Value: json.RawMessage(value)}
	if unit != "" {
		field.Unit = &unit
	}
	return field
}

func normalizeFixture(t *testing.T, input Input) Result {
	t.Helper()
	result, err := Normalize(input)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func requireField(t *testing.T, result Result, key FieldKey, reason SelectionReason, value string) Field {
	t.Helper()
	for _, field := range result.Passport.Fields {
		if field.Key == key {
			if field.Reason != reason || string(field.Value.Data) != value {
				t.Fatalf("%#v: expected %v %q, got %v %q", key, reason, value, field.Reason, field.Value.Data)
			}
			return field
		}
	}
	t.Fatalf("missing field %#v in %#v", key, result)
	return Field{}
}
