package adapter

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"sync"
	"testing"

	libraryapp "xianyu-go/internal/application/library"
	resaleapp "xianyu-go/internal/application/resale"
)

// fakeResaleVisionLibrarySource 是内存版图片库读取端口，记录每次调用的用户与图片主键。
type fakeResaleVisionLibrarySource struct {
	// mu 保护全部字段；测试主协程与断言可能并发访问。
	mu sync.Mutex
	// calls 记录 ImageContent 被调用的次数。
	calls int
	// gotUserIDs 按调用顺序记录收到的用户主键。
	gotUserIDs []int64
	// gotImageIDs 按调用顺序记录收到的图片主键。
	gotImageIDs []int64
	// content 决定每次调用返回的元数据、字节与失败原因。
	content func(id int64) (libraryapp.Image, []byte, error)
}

// ImageContent 记录调用参数并转发给预设的内容函数。
func (f *fakeResaleVisionLibrarySource) ImageContent(_ context.Context, userID, imageID int64) (libraryapp.Image, []byte, error) {
	f.mu.Lock()
	f.calls++
	f.gotUserIDs = append(f.gotUserIDs, userID)
	f.gotImageIDs = append(f.gotImageIDs, imageID)
	// content 在解锁前快照内容函数，避免在锁外读取被并发改写的字段。
	content := f.content
	f.mu.Unlock()
	return content(imageID)
}

// callCount 返回已收到的调用次数，用于确认错误路径没有重复读取图片。
func (f *fakeResaleVisionLibrarySource) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// encodeTestResaleVisionImage 把指定格式的小尺寸纯色图片编码为测试字节。
// format 取 png、jpeg 或 gif；编码失败直接终止测试。
func encodeTestResaleVisionImage(t *testing.T, format string) []byte {
	t.Helper()
	// img 是 4×4 的测试画布，尺寸足够让各解码器正常解析头部。
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	// buf 保存编码后的图片字节。
	var buf bytes.Buffer
	// switch 按格式选择对应编码器；未知格式直接终止测试。
	switch format {
	case "png":
		// encodeErr 保存 PNG 编码失败原因。
		if encodeErr := png.Encode(&buf, img); encodeErr != nil {
			t.Fatalf("PNG 编码失败: %v", encodeErr)
		}
	case "jpeg":
		// encodeErr 保存 JPEG 编码失败原因。
		if encodeErr := jpeg.Encode(&buf, img, nil); encodeErr != nil {
			t.Fatalf("JPEG 编码失败: %v", encodeErr)
		}
	case "gif":
		// encodeErr 保存 GIF 编码失败原因。
		if encodeErr := gif.Encode(&buf, img, nil); encodeErr != nil {
			t.Fatalf("GIF 编码失败: %v", encodeErr)
		}
	default:
		t.Fatalf("未知测试图片格式: %s", format)
	}
	return buf.Bytes()
}

// buildTestResaleVisionPNGHeader 构造仅含签名与 IHDR 块的 PNG 头，用于触发超像素上限校验。
// width、height 是声明尺寸；IHDR 数据与 CRC 按 PNG 规范大端写入，使 DecodeConfig 能读出尺寸。
func buildTestResaleVisionPNGHeader(width, height uint32) []byte {
	// signature 是 PNG 固定 8 字节文件签名。
	signature := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	// ihdrData 是 13 字节 IHDR 数据：宽、高、位深 8、颜色类型 2、压缩 0、过滤 0、隔行 0。
	ihdrData := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdrData[0:4], width)
	binary.BigEndian.PutUint32(ihdrData[4:8], height)
	ihdrData[8] = 8
	ihdrData[9] = 2
	// chunk 保存「长度 + 类型 + 数据 + CRC」的完整 IHDR 块。
	chunk := make([]byte, 0, 25)
	// length 是 4 字节大端块长度，恒为 13。
	length := make([]byte, 4)
	binary.BigEndian.PutUint32(length, 13)
	chunk = append(chunk, length...)
	chunk = append(chunk, []byte("IHDR")...)
	chunk = append(chunk, ihdrData...)
	// crc 是「类型 + 数据」的 CRC32 校验值。
	crc := make([]byte, 4)
	binary.BigEndian.PutUint32(crc, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdrData...)))
	chunk = append(chunk, crc...)
	return append(signature, chunk...)
}

// newTestResaleVisionImageSource 构造注入了预设内容函数的视觉图片适配器。
// content 是每次读取返回的元数据、字节与失败原因。
func newTestResaleVisionImageSource(t *testing.T, content func(id int64) (libraryapp.Image, []byte, error)) (*ResaleVisionImageSource, *fakeResaleVisionLibrarySource) {
	t.Helper()
	// library 是记录调用的图片库替身。
	library := &fakeResaleVisionLibrarySource{content: content}
	// source、err 保存构造结果与失败原因。
	source, err := NewResaleVisionImageSource(library)
	if err != nil {
		t.Fatalf("NewResaleVisionImageSource: %v", err)
	}
	return source, library
}

// assertResaleVisionValidationMessage 断言错误是应用层 ValidationError 且消息精确匹配。
// err 是待检查错误；wantMessage 是期望的完整消息。
func assertResaleVisionValidationMessage(t *testing.T, err error, wantMessage string) {
	t.Helper()
	// validationErr 是类型断言后的校验错误。
	var validationErr *resaleapp.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("期望 ValidationError，got %T: %v", err, err)
	}
	if validationErr.Message != wantMessage {
		t.Fatalf("校验消息不符: got %q want %q", validationErr.Message, wantMessage)
	}
}

// TestResaleVisionImageSourceAcceptsSupportedImages 验证 PNG、JPEG、GIF 与 WebP 都通过校验并返回嗅探后的 MIME 与原始字节。
func TestResaleVisionImageSourceAcceptsSupportedImages(t *testing.T) {
	// webpBytes 是满足嗅探特征的最小 WebP 字节；标准库没有 WebP 解码器，适配器只做 MIME 与字节校验。
	webpBytes := []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")
	// cases 是「名称、字节、声明类型、期望 MIME」组合；声明类型带空白时也应被归一后匹配。
	cases := []struct {
		// name 是子测试名称。
		name string
		// data 是图片原始字节。
		data []byte
		// declaredType 是图片库元数据里声明的内容类型。
		declaredType string
		// wantMime 是期望返回的 MIME 类型。
		wantMime string
	}{
		{name: "PNG", data: encodeTestResaleVisionImage(t, "png"), declaredType: "image/png", wantMime: "image/png"},
		{name: "JPEG", data: encodeTestResaleVisionImage(t, "jpeg"), declaredType: "image/jpeg", wantMime: "image/jpeg"},
		{name: "GIF", data: encodeTestResaleVisionImage(t, "gif"), declaredType: "image/gif", wantMime: "image/gif"},
		{name: "WebP", data: webpBytes, declaredType: "image/webp", wantMime: "image/webp"},
		{name: "声明类型带空白", data: encodeTestResaleVisionImage(t, "png"), declaredType: " IMAGE/PNG ", wantMime: "image/png"},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// source、library 是注入替身的图片适配器与记录替身。
			source, library := newTestResaleVisionImageSource(t, func(int64) (libraryapp.Image, []byte, error) {
				return libraryapp.Image{ID: 7, UserID: 3, ContentType: testCase.declaredType}, testCase.data, nil
			})
			// image、readErr 保存读取结果与失败原因。
			image, readErr := source.ImageContent(context.Background(), 3, 7)
			if readErr != nil {
				t.Fatalf("ImageContent: %v", readErr)
			}
			if image.ContentType != testCase.wantMime {
				t.Fatalf("返回 MIME 必须是嗅探结果: got %q want %q", image.ContentType, testCase.wantMime)
			}
			if !bytes.Equal(image.Data, testCase.data) {
				t.Fatalf("返回字节必须与图片库原始字节一致")
			}
			if library.callCount() != 1 || len(library.gotUserIDs) != 1 || library.gotUserIDs[0] != 3 || library.gotImageIDs[0] != 7 {
				t.Fatalf("必须按原样透传用户与图片主键: calls=%d users=%v images=%v", library.callCount(), library.gotUserIDs, library.gotImageIDs)
			}
		})
	}
}

// TestResaleVisionImageSourceRejectsInvalidContent 验证空字节、超限、非法 MIME、声明不一致、坏头部与超像素都被拒绝。
func TestResaleVisionImageSourceRejectsInvalidContent(t *testing.T) {
	// pngBytes 是合法 PNG 字节，用于构造声明不一致与超像素场景。
	pngBytes := encodeTestResaleVisionImage(t, "png")
	// cases 是「名称、字节、声明类型、期望消息」组合，覆盖全部内容校验失败分支。
	cases := []struct {
		// name 是子测试名称。
		name string
		// data 是图片原始字节。
		data []byte
		// declaredType 是图片库元数据里声明的内容类型。
		declaredType string
		// wantMessage 是期望的完整校验消息。
		wantMessage string
	}{
		{name: "空字节", data: nil, declaredType: "image/png", wantMessage: "图片内容为空"},
		{name: "超过单张上限", data: bytes.Repeat([]byte{0x41}, libraryapp.MaxImageBytes+1), declaredType: "image/png", wantMessage: "单张图片不能超过 10 MiB"},
		{name: "非图片字节", data: []byte("hello world"), declaredType: "text/plain", wantMessage: "图片类型不受支持，仅支持 PNG、JPEG、GIF 或 WebP"},
		{name: "PNG 字节声明 JPEG", data: pngBytes, declaredType: "image/jpeg", wantMessage: "图片类型与内容不一致"},
		{name: "PNG 字节声明缺失", data: pngBytes, declaredType: "", wantMessage: "图片类型与内容不一致"},
		{name: "截断 PNG 头", data: []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0}, declaredType: "image/png", wantMessage: "图片内容无法解析"},
		{name: "超过像素上限", data: buildTestResaleVisionPNGHeader(5000, 4000), declaredType: "image/png", wantMessage: "图片像素不能超过 1600 万"},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// source、_ 是注入替身的图片适配器与记录替身。
			source, _ := newTestResaleVisionImageSource(t, func(int64) (libraryapp.Image, []byte, error) {
				return libraryapp.Image{ID: 1, ContentType: testCase.declaredType}, testCase.data, nil
			})
			// image、readErr 保存读取结果与失败原因。
			image, readErr := source.ImageContent(context.Background(), 1, 1)
			if readErr == nil {
				t.Fatalf("非法内容必须拒绝，got image=%+v", image)
			}
			assertResaleVisionValidationMessage(t, readErr, testCase.wantMessage)
		})
	}
}

// TestResaleVisionImageSourceAcceptsExactPixelLimit 验证恰好 1600 万像素的 PNG 头通过上限校验（条件为严格大于拒绝）。
func TestResaleVisionImageSourceAcceptsExactPixelLimit(t *testing.T) {
	// header 是 4000×4000 的 PNG 头，像素总数恰好等于上限。
	header := buildTestResaleVisionPNGHeader(4000, 4000)
	// source、_ 是注入替身的图片适配器与记录替身。
	source, _ := newTestResaleVisionImageSource(t, func(int64) (libraryapp.Image, []byte, error) {
		return libraryapp.Image{ID: 1, ContentType: "image/png"}, header, nil
	})
	// image、readErr 保存读取结果与失败原因。
	image, readErr := source.ImageContent(context.Background(), 1, 1)
	if readErr != nil {
		t.Fatalf("恰好达到像素上限必须通过: %v", readErr)
	}
	if image.ContentType != "image/png" {
		t.Fatalf("返回 MIME 不符: %q", image.ContentType)
	}
}

// TestResaleVisionImageSourceMapsLibraryErrors 验证图片不存在映射为应用层哨兵，其他错误保留原因与原错误链。
func TestResaleVisionImageSourceMapsLibraryErrors(t *testing.T) {
	// notFoundSource、_ 是底层返回图片不存在的适配器。
	notFoundSource, _ := newTestResaleVisionImageSource(t, func(int64) (libraryapp.Image, []byte, error) {
		return libraryapp.Image{}, nil, libraryapp.ErrImageNotFound
	})
	// _, notFoundErr 保存读取结果与失败原因。
	_, notFoundErr := notFoundSource.ImageContent(context.Background(), 1, 2)
	if !errors.Is(notFoundErr, resaleapp.ErrImageNotFound) {
		t.Fatalf("必须映射为应用层 ErrImageNotFound，got %v", notFoundErr)
	}
	if errors.Is(notFoundErr, libraryapp.ErrImageNotFound) {
		t.Fatalf("必须是裸替换而不是保留图片库哨兵链: %v", notFoundErr)
	}
	if notFoundErr.Error() != resaleapp.ErrImageNotFound.Error() {
		t.Fatalf("映射后的错误消息不符: %q", notFoundErr.Error())
	}

	// rootCause 是模拟图片库存储故障的底层错误。
	rootCause := errors.New("图片库存储不可用")
	// failureSource、_ 是底层返回普通错误的适配器。
	failureSource, _ := newTestResaleVisionImageSource(t, func(int64) (libraryapp.Image, []byte, error) {
		return libraryapp.Image{}, nil, rootCause
	})
	// _, failureErr 保存读取结果与失败原因。
	_, failureErr := failureSource.ImageContent(context.Background(), 1, 2)
	if !errors.Is(failureErr, rootCause) || !strings.Contains(failureErr.Error(), "读取视觉图片失败") {
		t.Fatalf("其他错误必须包装且保留原错误链: %v", failureErr)
	}
}

// TestResaleVisionImageSourceRejectsUninitialized 验证构造与未装配状态都明确拒绝。
func TestResaleVisionImageSourceRejectsUninitialized(t *testing.T) {
	// source、constructErr 保存构造结果与失败原因。
	source, constructErr := NewResaleVisionImageSource(nil)
	if constructErr == nil || source != nil || constructErr.Error() != "视觉图片读取依赖图片库端口不能为空" {
		t.Fatalf("图片库端口缺失必须拒绝构造，got source=%v err=%v", source, constructErr)
	}
	// nilSource 是未构造的适配器，方法必须在空指针上安全拒绝。
	var nilSource *ResaleVisionImageSource
	// zeroSource 是缺少图片库端口的零值适配器。
	zeroSource := &ResaleVisionImageSource{}
	// cases 是「名称、适配器」组合，覆盖空指针与零值结构两种未装配状态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// source 是待测适配器。
		source *ResaleVisionImageSource
	}{
		{name: "空指针适配器", source: nilSource},
		{name: "缺少图片库端口", source: zeroSource},
	}
	// testCase 是当前遍历的未装配用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// image、readErr 保存读取结果与失败原因。
			image, readErr := testCase.source.ImageContent(context.Background(), 1, 1)
			if readErr == nil || readErr.Error() != "视觉图片读取适配器未初始化" {
				t.Fatalf("未装配必须拒绝，got err=%v", readErr)
			}
			if image.ContentType != "" || len(image.Data) != 0 {
				t.Fatalf("拒绝时不得返回图片内容")
			}
		})
	}
}

// TestNormalizeResaleVisionDetectedMime 验证嗅探结果归一：去空白、截参数、转小写。
func TestNormalizeResaleVisionDetectedMime(t *testing.T) {
	// cases 是「输入、期望输出」组合。
	cases := []struct {
		// input 是待归一文本。
		input string
		// want 是期望输出。
		want string
	}{
		{input: "", want: ""},
		{input: "   ", want: ""},
		{input: "text/plain; charset=utf-8", want: "text/plain"},
		{input: " IMAGE/PNG ", want: "image/png"},
		{input: "image/jpeg; q=1", want: "image/jpeg"},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		// got 是归一后的结果。
		got := normalizeResaleVisionDetectedMime(testCase.input)
		if got != testCase.want {
			t.Fatalf("normalizeResaleVisionDetectedMime(%q) = %q want %q", testCase.input, got, testCase.want)
		}
	}
}

// TestIsResaleVisionAllowedMime 验证只有四种图片 MIME 在白名单内。
func TestIsResaleVisionAllowedMime(t *testing.T) {
	// allowed 是允许的 MIME 列表。
	allowed := []string{"image/png", "image/jpeg", "image/gif", "image/webp"}
	// mimeType 是当前遍历的允许项。
	for _, mimeType := range allowed {
		if !isResaleVisionAllowedMime(mimeType) {
			t.Fatalf("白名单必须接受 %q", mimeType)
		}
	}
	// rejected 是必须被拒绝的 MIME 列表，含大小写与带空白变体。
	rejected := []string{"", "text/plain", "IMAGE/PNG", " image/png ", "image/bmp"}
	// mimeType 是当前遍历的拒绝项。
	for _, mimeType := range rejected {
		if isResaleVisionAllowedMime(mimeType) {
			t.Fatalf("白名单必须拒绝 %q", mimeType)
		}
	}
}

// TestResaleDependenciesExposeVisionFactories 验证转卖依赖入口的 nil 接收者语义与正常构造返回非 nil。
func TestResaleDependenciesExposeVisionFactories(t *testing.T) {
	// nilDeps 是未构造的依赖容器，用于确认各工厂对 nil 接收者安全。
	var nilDeps *ResaleDependencies
	if nilDeps.NewResaleAIVisionConfigReader() != nil || nilDeps.NewResaleAIOcrConfigReader() != nil || nilDeps.NewResaleAIDenoiseConfigReader() != nil {
		t.Fatalf("nil 接收者的配置读取器工厂必须返回 nil")
	}
	// 视觉解析工厂在 nil 接收者上必须返回「转卖依赖未初始化」。
	if _, err := nilDeps.NewResaleAIVisionParser(&fakeResaleAIConfig{}); err == nil || err.Error() != "转卖依赖未初始化" {
		t.Fatalf("nil 接收者的视觉解析工厂必须拒绝，got err=%v", err)
	}
	// 面单识别工厂在 nil 接收者上必须返回「转卖依赖未初始化」。
	if _, err := nilDeps.NewResaleAIOcrParser(&fakeResaleAIConfig{}); err == nil || err.Error() != "转卖依赖未初始化" {
		t.Fatalf("nil 接收者的面单识别工厂必须拒绝，got err=%v", err)
	}
	// 去噪工厂在 nil 接收者上必须返回「转卖依赖未初始化」。
	if _, err := nilDeps.NewResaleAIDenoiseParser(&fakeResaleAIConfig{}); err == nil || err.Error() != "转卖依赖未初始化" {
		t.Fatalf("nil 接收者的去噪工厂必须拒绝，got err=%v", err)
	}
	// library 是查询次数为零的图片库替身，仅用于满足工厂的非空校验。
	library := &fakeResaleVisionLibrarySource{content: func(int64) (libraryapp.Image, []byte, error) {
		return libraryapp.Image{}, nil, libraryapp.ErrImageNotFound
	}}
	// 图片读取工厂在 nil 接收者上必须返回「转卖依赖未初始化」。
	if _, err := nilDeps.NewResaleVisionImageSource(library); err == nil || err.Error() != "转卖依赖未初始化" {
		t.Fatalf("nil 接收者的图片读取工厂必须拒绝，got err=%v", err)
	}

	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// deps、depsErr 保存正常构造结果与失败原因。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	if deps.NewResaleAIVisionConfigReader() == nil || deps.NewResaleAIOcrConfigReader() == nil || deps.NewResaleAIDenoiseConfigReader() == nil {
		t.Fatalf("正常容器必须返回非 nil 配置读取器")
	}
	// config 是正常容器构造的配置读取器，供解析器工厂满足非空校验。
	config := deps.NewResaleAIVisionConfigReader()
	// 正常容器上视觉解析工厂必须构造成功。
	if _, err := deps.NewResaleAIVisionParser(config); err != nil {
		t.Fatalf("NewResaleAIVisionParser: %v", err)
	}
	// 正常容器上面单识别工厂必须构造成功。
	if _, err := deps.NewResaleAIOcrParser(config); err != nil {
		t.Fatalf("NewResaleAIOcrParser: %v", err)
	}
	// 正常容器上去噪工厂必须构造成功。
	if _, err := deps.NewResaleAIDenoiseParser(config); err != nil {
		t.Fatalf("NewResaleAIDenoiseParser: %v", err)
	}
	// 正常容器上图片读取工厂必须构造成功。
	if _, err := deps.NewResaleVisionImageSource(library); err != nil {
		t.Fatalf("NewResaleVisionImageSource: %v", err)
	}
}
