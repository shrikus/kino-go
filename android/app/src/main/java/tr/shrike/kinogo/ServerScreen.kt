package tr.shrike.kinogo

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.Outline
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.LayerDrawable
import android.graphics.drawable.StateListDrawable
import android.text.InputType
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.ViewOutlineProvider
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView

/**
 * The start screen: the server's address, over the WebView — the look of the Samsung app's (tizen/index.html): dark,
 * the yellow accent, one card in the middle. For a remote (the field, Down, the button) and for a finger. onOpen gets
 * what was typed; the activity checks it and answers with checking() or ask().
 */
@SuppressLint("ViewConstructor")
class ServerScreen(private val activity: Activity, private val onOpen: (String) -> Unit) : ScrollView(activity) {
    private val field: EditText
    private val error: TextView
    private val button: TextView
    private val keys: TextView
    private val form: LinearLayout
    private val going: LinearLayout
    private val goingText: TextView

    init {
        isFillViewport = true
        isClickable = true // nothing under it is touched
        visibility = View.GONE
        val card = Card(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(32), dp(32), dp(32), dp(28))
            background = GradientDrawable().apply {
                setColor(CARD)
                cornerRadius = dp(18).toFloat()
                setStroke(dp(1), Color.argb(16, 255, 255, 255))
            }
        }

        val brand = row()
        brand.addView(ImageView(activity).apply {
            setImageResource(R.drawable.icon)
            clipToOutline = true
            outlineProvider = object : ViewOutlineProvider() {
                override fun getOutline(v: View, o: Outline) = o.setRoundRect(0, 0, v.width, v.height, dp(15).toFloat())
            }
        }, LinearLayout.LayoutParams(dp(64), dp(64)))
        val names = LinearLayout(activity).apply { orientation = LinearLayout.VERTICAL }
        val name = row()
        name.addView(text(34f, TEXT, true).apply { text = "Kino" })
        name.addView(text(34f, ACCENT, true).apply { text = "Go" })
        names.addView(name)
        names.addView(text(15f, MUTED).apply { setText(R.string.server_about) })
        brand.addView(names, LinearLayout.LayoutParams(0, WRAP, 1f).apply { leftMargin = dp(16) })
        card.addView(brand)

        form = LinearLayout(activity).apply { orientation = LinearLayout.VERTICAL }
        field = EditText(activity).apply {
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            // the keyboard's own full-screen editor would hide the card; its Go key opens
            imeOptions = EditorInfo.IME_ACTION_GO or EditorInfo.IME_FLAG_NO_EXTRACT_UI or EditorInfo.IME_FLAG_NO_FULLSCREEN
            setSingleLine()
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 20f)
            setTextColor(TEXT)
            setHintTextColor(Color.parseColor("#555c66"))
            setHint(R.string.server_example)
            contentDescription = context.getString(R.string.server_title)
            setPadding(dp(18), dp(14), dp(18), dp(14))
            background = states(box(FIELD, ACCENT, 12), box(FIELD, LINE, 12))
            setOnEditorActionListener { _, action, event ->
                if (action == EditorInfo.IME_ACTION_GO || (event != null && action == EditorInfo.IME_NULL)) open()
                true
            }
        }
        form.addView(field, below(24))
        form.addView(text(14f, MUTED).apply {
            setText(R.string.server_hint)
            setLineSpacing(0f, 1.2f)
        }, below(12))
        error = text(15f, Color.parseColor("#ff6b68")).apply { visibility = View.GONE }
        form.addView(error, below(12))
        val actions = row()
        button = text(18f, Color.parseColor("#111111"), true).apply {
            setText(R.string.ok)
            gravity = Gravity.CENTER
            isFocusable = true
            isClickable = true
            minHeight = dp(48)
            setPadding(dp(32), dp(10), dp(32), dp(10))
            background = states(box(ACCENT, Color.WHITE, 30), box(ACCENT, ACCENT, 30))
            setOnClickListener { open() }
        }
        actions.addView(button)
        keys = text(14f, MUTED)
        actions.addView(keys, LinearLayout.LayoutParams(0, WRAP, 1f).apply { leftMargin = dp(16) })
        form.addView(actions, below(20))
        card.addView(form)

        going = row().apply { visibility = View.GONE }
        going.addView(ProgressBar(activity).apply { indeterminateTintList = ColorStateList.valueOf(ACCENT) },
            LinearLayout.LayoutParams(dp(36), dp(36)))
        goingText = text(18f, TEXT)
        going.addView(goingText, LinearLayout.LayoutParams(0, WRAP, 1f).apply { leftMargin = dp(16) })
        card.addView(going, below(28))

        val middle = LinearLayout(activity).apply {
            gravity = Gravity.CENTER
            setPadding(dp(16), dp(16), dp(16), dp(16))
        }
        middle.addView(card, LinearLayout.LayoutParams(MATCH, WRAP))
        addView(middle, LayoutParams(MATCH, WRAP))
    }

    val shown get() = visibility == View.VISIBLE

    // ask: the form, with what went wrong. retry — a first start (an address stands in the field already) or a server
    // that did not answer: the button has the focus (OK opens, no keyboard in the way); else the field.
    fun ask(address: String, wrong: String, canCancel: Boolean, retry: Boolean = false) {
        visibility = View.VISIBLE
        going.visibility = View.GONE
        form.visibility = View.VISIBLE
        field.setText(address)
        field.setSelection(field.text.length)
        error.text = wrong
        error.visibility = if (wrong.isEmpty()) View.GONE else View.VISIBLE
        keys.setText(if (canCancel) R.string.server_back_cancel else R.string.server_back_exit)
        // once it is laid out: asked before (the app's start) the focus went to the page under this screen, and a
        // remote's OK with it
        post { if (shown && form.visibility == View.VISIBLE) (if (retry) button else field).requestFocus() }
    }

    fun checking(address: String) {
        form.visibility = View.GONE
        going.visibility = View.VISIBLE
        goingText.text = context.getString(R.string.server_checking, address)
    }

    fun hide() {
        hideKeyboard()
        visibility = View.GONE
    }

    private fun open() {
        if (going.visibility == View.VISIBLE) return
        hideKeyboard()
        onOpen(field.text.toString().trim())
    }

    private fun hideKeyboard() {
        (activity.getSystemService(Context.INPUT_METHOD_SERVICE) as InputMethodManager).hideSoftInputFromWindow(windowToken, 0)
    }

    // the background's two glows, as large as the screen
    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        fun glow(color: Int, x: Float, y: Float, r: Float) =
            GradientDrawable(GradientDrawable.Orientation.TOP_BOTTOM, intArrayOf(color, color and 0xffffff)).apply {
                gradientType = GradientDrawable.RADIAL_GRADIENT
                setGradientCenter(x, y)
                gradientRadius = r
            }
        val size = maxOf(w, h).toFloat()
        background = LayerDrawable(arrayOf(ColorDrawable(BACK), glow(Color.argb(41, 242, 194, 48), 0.5f, 0f, size * 0.42f),
            glow(Color.argb(26, 239, 83, 80), 1f, 1f, size * 0.4f)))
    }

    // Card: as wide as the screen lets it, 570dp at most (a TV)
    private inner class Card(c: Context) : LinearLayout(c) {
        override fun onMeasure(w: Int, h: Int) {
            val most = minOf(MeasureSpec.getSize(w), dp(570))
            super.onMeasure(MeasureSpec.makeMeasureSpec(most, MeasureSpec.EXACTLY), h)
        }
    }

    private fun row() = LinearLayout(activity).apply { gravity = Gravity.CENTER_VERTICAL }

    private fun text(size: Float, color: Int, bold: Boolean = false) = TextView(activity).apply {
        setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
        setTextColor(color)
        if (bold) typeface = Typeface.create("sans-serif", Typeface.BOLD)
    }

    private fun below(margin: Int) = LinearLayout.LayoutParams(MATCH, WRAP).apply { topMargin = dp(margin) }

    private fun box(fill: Int, stroke: Int, radius: Int) = GradientDrawable().apply {
        setColor(fill)
        setStroke(dp(2), stroke)
        cornerRadius = dp(radius).toFloat()
    }

    private fun states(focused: GradientDrawable, plain: GradientDrawable) = StateListDrawable().apply {
        addState(intArrayOf(android.R.attr.state_focused), focused)
        addState(intArrayOf(), plain)
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density + 0.5f).toInt()

    private companion object {
        const val WRAP = ViewGroup.LayoutParams.WRAP_CONTENT
        const val MATCH = ViewGroup.LayoutParams.MATCH_PARENT
        val BACK = Color.parseColor("#0e1014")
        val CARD = Color.parseColor("#f0191c22")
        val FIELD = Color.parseColor("#12151a")
        val LINE = Color.parseColor("#2b303a")
        val TEXT = Color.parseColor("#eef0f3")
        val MUTED = Color.parseColor("#9aa2af")
        val ACCENT = Color.parseColor("#f2c230")
    }
}
