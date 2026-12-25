# Implemented built-in functions

One section per family (the core families are one source file each, the
later ones a group of files sharing a prefix). Append your family's section
when you add a file; keep names sorted within a section. A name registered
twice is not an error (the later registration wins), but please check this
list first.

## intrinsics (interp/funcs.go, registered by interp.New)

nargin nargout

## core: sizes and constructors (core_size.go)

Inf NA NaN I J cell columns e eps eye false flintmax i inf intmax intmin
isempty isnull j length nan ndims numel ones pi realmax realmin rows size
true zeros

## core: classes, conversions, predicates (core_types.go)

cellstr char class double int16 int32 int64 int8 is_function_handle isa isbool
iscell iscellstr ischar iscolumn iscomplex isequal isfield isfloat isinf
isinteger islogical ismatrix isna isnan isnumeric isreal isrow isscalar issquare
isstruct isvector logical single uint16 uint32 uint64 uint8

## core: printing, errors, warnings (core_io.go)

beep disp display error fdisp fflush format fprintf fputs input keyboard
lasterr lastwarn more print_usage printf puts rethrow sprintf stderr stdout
warning

(input and keyboard always fail with "not available in embedded mode";
fprintf/fputs/fdisp accept only the file ids 1 and 2.)

## core: evaluation, handles, workspace (core_eval.go)

clear clearvars deal eval evalc exist exit feval func2str isargout isglobal
isvarname nargchk narginchk nargoutchk quit str2func who whos

## core: time, random numbers, environment (core_system.go)

OCTAVE_VERSION clock cputime date drawnow isdeployed now pause rand randi
randn randperm tic time toc version

(pause and drawnow are no-ops.)

## core: operator function forms and concatenation (core_ops.go)

and cat colon ctranspose eq ge gt horzcat ldivide le lt minus mldivide
mpower mrdivide mtimes ne not or plus power rdivide times transpose uminus
uplus vertcat xor

## mathematics: elementwise, reductions, number theory, statistics (math_*.go)

abs acos acosh all angle any arg asin asinh atan atan2 atanh beta bitand bitor
bitshift bitxor cast cbrt ceil center complex conj corr corrcoef cos cosh cot
cov cross csc cummax cummin cumprod cumsum cumtrapz deg2rad diff dot erf erfc
erfcinv erfinv exp expm1 factor factorial fix floor gamma gammaln gcd hypot
idivide imag isfinite isprime lcm lgamma log log10 log1p log2 max mean meansq
median min mod mode nchoosek nextpow2 nnz nthroot pow2 primes prod rad2deg
range real reallog realpow realsqrt rem round sec sign signbit sin sinh sqrt
std sum sumsq tan tanh trapz var
bitcmp bitget bitset nonzeros nzmax

## arrays: construction, shape, search, sort/set, interpolation (arr_*.go)

accumarray blkdiag circshift common_size diag filter find flip fliplr flipud
full gradient hilb histc ind2sub interp1 intersect ipermute ismember issorted
issparse linspace logspace lookup magic meshgrid ndgrid nnz pascal permute
postpad prepad repmat reshape resize rot90 setdiff setxor size_equal sort
sortrows sparse squeeze sub2ind toeplitz tril triu union unique vander vec
gallery hadamard hankel invhilb rosser shiftdim wilkinson

## strings: basics, comparison, conversion, search, regexp, dates (str_*.go)

base2dec bin2dec blanks cstrcat datestr deblank dec2base dec2bin dec2hex
do_string_escapes endsWith hex2dec ifelse index int2str isalnum isalpha
isascii iscntrl isdigit isgraph iskeyword isletter islower isprint ispunct isspace isstring isupper isxdigit
lower mat2str merge num2str ostrsplit regexp regexpi regexprep regexptranslate
rindex sscanf startsWith str2double str2num strcat strcmp strcmpi strfind
strjoin strjust strncmp strncmpi strread strrep strsplit strtok strtrim
strchr strvcat substr textscan tolower toupper undo_string_escapes upper
validatestring

## cells, structs, function tools, validation (cs_*.go)

arrayfun assert assignin bsxfun cell2mat cell2struct cellfun evalin fieldnames
functions getfield inputParser isequaln isjava ismethod isobject mat2cell
nthargout num2cell numfields orderfields rmfield setfield struct struct2cell
structfun subsasgn subsref substruct typecast validateattributes

## linear algebra, polynomials, ODE, optimisation, quadrature (la_*.go)

balance chol compan cond conv deconv det eig expm fminbnd fminsearch fsolve
fzero hess integral inv inverse isbanded isdefinite isdiag ishermitian
issymmetric istril istriu kron linsolve logm lu norm null ode23 ode45 odeget
odeset optimget optimset orth pinv poly polyder polyfit polyint polyval
polyvalm qr quad quadgk quadv rank rcond roots rref schur sqrtm svd trace
vecnorm
conv2 polyaffine polyout polyreduce

## plotting (plt_*.go)

area autumn available_graphics_toolkits axes axis bar bar3 barh box caxis cla
clf clim close colorbar colormap colororder contour contour3 contourf cool
copper errorbar figure fill gca gcf get ginput graphics_toolkit gray grid
groot hgsave hist hold hot hsv hsv2rgb image imagesc imshow isaxes isfigure
ishandle ishghandle ishold jet legend line loglog mesh meshc meshz newplot
patch pcolor pie plot plot3 polar print quiver quiver3 rectangle refresh
rgb2gray rgb2hsv ribbon saveas scatter scatter3 semilogx semilogy set shg
spring stairs stem subplot summer surf surfc surfl text title viridis
waitforbuttonpress waterfall winter xlabel xlim xticklabels xticks ylabel ylim
yticklabels yticks zlabel

## Non-retaining built-ins

Functions declared with `in.MarkNonRetaining(...)` receive variables
without the shared mark (see interp.Interp.MarkNonRetaining). Only pure
inspection functions qualify: they must not keep, return or embed their
arguments. Currently: size numel ndims rows columns length isempty isnull
size_equal class isa and the is* predicates above, isequal, exist,
isvarname, isargout, narginchk nargoutchk nargchk, disp display printf
fprintf puts fputs fdisp.

## Maps (map_bi.go)

containers.Map (constructor, resolved as a package function), keys values
isKey remove; numel length isempty isobject are wrapped to dispatch on a
map. The object is value.Map; method bodies are interp.MapMethod.
