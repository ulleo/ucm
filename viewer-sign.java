import java.io.ByteArrayOutputStream;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.util.Base64;
import java.util.Arrays;

// 本机试用在标准输入的签名原文前加一行口令。逐字节读取，避免提前读入原文。
class ViewerSign {
    private static char[] localPassword() throws Exception {
        var bytes = new ByteArrayOutputStream();
        for (int b; (b = System.in.read()) != '\n'; ) {
            if (b < 0) throw new IllegalArgumentException("缺少 Viewer 签名口令");
            bytes.write(b);
        }
        return bytes.toString(StandardCharsets.UTF_8).toCharArray();
    }

    public static void main(String[] args) throws Exception {
        boolean local = args.length == 2;
        var alias = local ? args[1] : System.getenv("UCM_VIEWER_KEY_ALIAS");
        var password = local ? localPassword() : System.getenv("UCM_VIEWER_STORE_PASSWORD").toCharArray();
        var keyPassword = local ? password : System.getenv("UCM_VIEWER_KEY_PASSWORD").toCharArray();
        KeyStore store;
        PrivateKey key;
        try {
            store = KeyStore.getInstance(new File(args[0]), password);
            key = (PrivateKey) store.getKey(alias, keyPassword);
        } finally {
            Arrays.fill(password, '\0');
            Arrays.fill(keyPassword, '\0');
        }
        var signer = Signature.getInstance(switch (key.getAlgorithm()) {
            case "RSA" -> "SHA256withRSA";
            case "EC" -> "SHA256withECDSA";
            default -> throw new IllegalArgumentException("不支持的 Viewer 签名类型");
        });
        signer.initSign(key);
        signer.update(System.in.readAllBytes());
        var base64 = Base64.getEncoder();
        System.out.println(base64.encodeToString(store.getCertificate(alias).getEncoded()));
        System.out.println(base64.encodeToString(signer.sign()));
    }
}
